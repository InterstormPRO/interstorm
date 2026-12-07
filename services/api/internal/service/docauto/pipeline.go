package docauto

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/google/uuid"

	attachmentdom "github.com/Paca-AI/api/internal/domain/attachment"
	docautodom "github.com/Paca-AI/api/internal/domain/docauto"
	platformdocauto "github.com/Paca-AI/api/internal/platform/docauto"
)

// maxScanBytes caps what the parse block reads from a task attachment; the OCR
// provider has its own, lower cap.
const maxScanBytes = 60 << 20

// scanAttachmentPage is how many attachments one list call pulls while readScan
// looks for a readable source, and scanAttachmentPages bounds how many calls it
// makes. The attachment list is ordered oldest first — that is the cursor
// contract the UI pages on — so reaching the newest file means walking to the
// end; the bound keeps a task with thousands of attachments from turning one
// block run into a hundred queries.
const (
	scanAttachmentPage  = 50
	scanAttachmentPages = 10
)

// --- parse ---------------------------------------------------------------------

// ParseTaskDocument reads the newest scan on the task, extracts the form's
// fields and validates them. The document is always stored; blocking issues
// put it in review and attach a JSON summary to the task so the reviewer sees
// exactly what to fix.
func (s *Service) ParseTaskDocument(ctx context.Context, in docautodom.ParseInput) (*docautodom.Document, error) {
	form, err := s.repo.GetForm(ctx, in.ProjectID, in.FormID)
	if err != nil {
		return nil, err
	}
	version, err := s.parseVersion(ctx, form, in)
	if err != nil {
		return nil, err
	}
	attachment, data, err := s.readScan(ctx, in.ProjectID, in.TaskID)
	if err != nil {
		return nil, err
	}
	ocr, err := s.recogniseSource(ctx, attachment, data)
	if err != nil {
		return nil, err
	}
	extraction, err := s.extractFields(ctx, version, ocr.Text, in.Strategy)
	if err != nil {
		return nil, err
	}
	values, maskIssues := normalizeValues(version.Fields, extraction.Values)
	issues := append(maskIssues, Evaluate(version.Fields, version.Rules, values, extraction.Confidence)...)
	issues = append(issues, repeatIssues(version.Fields, extraction.Rows)...)
	sortIssues(issues)
	doc := &docautodom.Document{
		ProjectID:     in.ProjectID,
		FormVersionID: version.ID,
		TaskID:        &in.TaskID,
		SourceFileID:  &attachment.FileID,
		// The recognised text is what the verification block later compares
		// each value against; keeping it here means the scan is read once.
		SourceText: ocr.Text,
		Values:     values,
		Confidence: extraction.Confidence,
		Evidence:   extraction.Evidence,
		RepeatRows: extraction.Rows,
		Issues:     issues,
		Status:     docautodom.DocumentParsed,
	}
	if doc.HasBlockingIssues() {
		doc.Status = docautodom.DocumentReviewRequired
	}
	if err := s.repo.CreateDocument(ctx, doc); err != nil {
		return nil, err
	}
	// CreateDocument replaces the struct with the row that came back, and a
	// degradation is not a column: it belongs to this run, so it is attached
	// after the write and read back by the automation engine for the step.
	doc.Warnings = extraction.Warnings
	if len(doc.Issues) > 0 {
		if err := s.attachReview(ctx, in, form, version, doc); err != nil {
			return nil, err
		}
	}
	return doc, nil
}

// parseVersion resolves the form version a parse run should use: the one the
// automation pinned, or the form's newest published version. GetVersion takes
// the form ID as well, so a version pinned from another form is rejected here
// rather than producing a document of a foreign shape.
func (s *Service) parseVersion(ctx context.Context, form *docautodom.Form, in docautodom.ParseInput) (*docautodom.FormVersion, error) {
	if in.VersionID != nil {
		return s.repo.GetVersion(ctx, form.ID, *in.VersionID)
	}
	return s.repo.LatestVersion(ctx, form.ID)
}

// readScan finds the newest attachment the block can get words out of and loads
// it. A scan the operator already turned into a PDF or a photo is picked up
// without asking which one to use, and so is a file that carries its own text —
// a Word contract, a workbook, a CSV. The newest wins, so re-uploading a better
// source before running the block works the way one expects.
func (s *Service) readScan(ctx context.Context, projectID, taskID uuid.UUID) (*attachmentFile, []byte, error) {
	pages, err := s.listScanCandidates(ctx, projectID, taskID)
	if err != nil {
		return nil, nil, err
	}
	// Each page arrives oldest first, so both walks run back to front and the
	// first readable file found is the newest one.
	var sawFile bool
	for i := len(pages) - 1; i >= 0; i-- {
		for j := len(pages[i]) - 1; j >= 0; j-- {
			att := pages[i][j]
			if att.File == nil {
				continue
			}
			sawFile = true
			if !s.readableSource(att.File.ContentType, att.File.FileName) {
				continue
			}
			data, contentType, err := s.files.GetAttachmentContent(ctx, projectID, taskID, att.ID)
			if err != nil {
				return nil, nil, err
			}
			if len(data) == 0 {
				continue
			}
			if len(data) > maxScanBytes {
				return nil, nil, fmt.Errorf("%w: the scan exceeds %d bytes", docautodom.ErrInvalidInput, maxScanBytes)
			}
			if contentType == "" {
				contentType = att.File.ContentType
			}
			return &attachmentFile{ID: att.ID, FileID: att.File.ID, FileName: att.File.FileName, ContentType: contentType}, data, nil
		}
	}
	if sawFile {
		// Naming the formats the block understands is the difference between an
		// operator re-uploading the right file and one guessing at a bug.
		return nil, nil, fmt.Errorf(
			"%w: none of the task's attachments is a PDF, an image, or a text-bearing file (.docx, .xlsx, .csv, .txt, ...)",
			docautodom.ErrNoSourceFile)
	}
	return nil, nil, docautodom.ErrNoSourceFile
}

// listScanCandidates walks the task's attachments page by page and returns them
// in the order the repository gave them: oldest page first. The last entry is
// therefore the task's newest file, which is where readScan starts looking.
func (s *Service) listScanCandidates(ctx context.Context, projectID, taskID uuid.UUID) ([][]*attachmentdom.TaskAttachment, error) {
	var (
		pages  [][]*attachmentdom.TaskAttachment
		cursor *string
	)
	for page := 0; page < scanAttachmentPages; page++ {
		attachments, hasMore, _, err := s.files.ListTaskAttachments(ctx, projectID, taskID, cursor, scanAttachmentPage)
		if err != nil {
			return nil, err
		}
		if len(attachments) == 0 {
			break
		}
		pages = append(pages, attachments)
		if !hasMore {
			break
		}
		next := attachmentdom.EncodeCursor(attachments[len(attachments)-1])
		cursor = &next
	}
	return pages, nil
}

type attachmentFile struct {
	ID     uuid.UUID
	FileID uuid.UUID
	// FileName and ContentType are what the digital branch keys on: the same
	// bytes read as a contract or as a scan depending on how they arrived.
	FileName    string
	ContentType string
}

// readableSource reports whether the block can pull words out of the file: either
// an OCR tier understands it — a PDF, a photo from a scanner or a phone — or the
// file carries its own text and the local extractor reads it without calling
// anything.
func (s *Service) readableSource(contentType, fileName string) bool {
	if isScannable(contentType, fileName) {
		return true
	}
	return s.digital != nil && s.digital.Digital(fileName, contentType)
}

// isScannable reports whether the OCR providers understand the file. PDFs and
// images cover every scanner and phone photo this feature is meant for.
func isScannable(contentType, fileName string) bool {
	ct := strings.ToLower(strings.TrimSpace(contentType))
	switch {
	case ct == "application/pdf", strings.HasPrefix(ct, "image/"):
		return true
	case ct == "" || ct == "application/octet-stream":
		name := strings.ToLower(fileName)
		return strings.HasSuffix(name, ".pdf") || strings.HasSuffix(name, ".png") ||
			strings.HasSuffix(name, ".jpg") || strings.HasSuffix(name, ".jpeg") ||
			strings.HasSuffix(name, ".tif") || strings.HasSuffix(name, ".tiff") ||
			strings.HasSuffix(name, ".bmp")
	default:
		return false
	}
}

func isImageContentType(contentType string) bool {
	ct := strings.ToLower(strings.TrimSpace(contentType))
	return strings.HasPrefix(ct, "image/")
}

// recogniseSource turns the file readScan picked into text. A file that carries
// its own words is decoded locally, first and without asking an engine: a Word
// contract already holds the words in its zip parts, and shipping those bytes to
// an OCR endpoint costs a round trip that ends in a rejection. A scan or a PDF
// goes through the tiers.
//
// An empty digital result is reported rather than handed to the OCR tiers: the
// tiers cannot read that file either, and "the docx has no text" is the answer.
func (s *Service) recogniseSource(ctx context.Context, src *attachmentFile, data []byte) (platformdocauto.OCRResult, error) {
	if s.digital != nil && s.digital.Digital(src.FileName, src.ContentType) {
		text, status := s.digital.Extract(ctx, src.FileName, src.ContentType, data)
		if strings.TrimSpace(text) == "" {
			return platformdocauto.OCRResult{}, fmt.Errorf("%w: %s carries no readable text (extraction status %q)",
				docautodom.ErrProviderFailed, src.FileName, status)
		}
		// There are no word boxes here, so the markup editor keeps its
		// structural view; the extracted values still come from the text.
		return platformdocauto.OCRResult{Text: text, Pages: 1}, nil
	}
	return s.recognise(ctx, data, src.ContentType)
}

// recognise reads the scan through the tiers in order of cost: the document
// worker first (local, level it and run Tesseract), then the paid classic OCR
// engine, then the vision model for images. A tier that returns text ends the
// chain; the words with their boxes travel with the text, because the markup
// editor and the anchor extraction both need them.
//
// A PDF is never sent to the vision model: rendering pages to images is out of
// this slice, and sending the PDF file itself would be rejected by every vision
// endpoint.
func (s *Service) recognise(ctx context.Context, data []byte, contentType string) (platformdocauto.OCRResult, error) {
	var workerErr error
	if s.worker != nil && s.worker.Configured() {
		res, err := s.worker.Recognize(ctx, data, contentType)
		switch {
		case err == nil && strings.TrimSpace(res.Text) != "":
			return res, nil
		case err != nil:
			workerErr = err
		default:
			workerErr = fmt.Errorf("%w: document worker returned no text", docautodom.ErrProviderFailed)
		}
	}

	ocrConfigured := s.ocr != nil && s.ocr.Configured()
	var ocrErr error
	if ocrConfigured {
		res, err := s.ocr.Recognize(ctx, data, contentType)
		if err == nil && strings.TrimSpace(res.Text) != "" {
			return res, nil
		}
		ocrErr = err
		if ocrErr == nil {
			ocrErr = fmt.Errorf("%w: OCR returned no text", docautodom.ErrProviderFailed)
		}
	} else {
		ocrErr = s.missingRecognitionTiers()
	}
	if isImageContentType(contentType) && s.vision != nil && s.vision.Available() {
		text, err := s.vision.Transcribe(ctx, data, contentType)
		if err != nil {
			return platformdocauto.OCRResult{}, fmt.Errorf("%w: vision fallback: %v", docautodom.ErrProviderFailed, err)
		}
		if strings.TrimSpace(text) != "" {
			return platformdocauto.OCRResult{Text: text, Pages: 1}, nil
		}
	}
	// When the cheap tier actually ran, its failure is the more actionable
	// report: it names the local service an operator can restart, while "OCR
	// not configured" only says the paid engine was never set up.
	if workerErr != nil && !ocrConfigured {
		return platformdocauto.OCRResult{}, workerErr
	}
	return platformdocauto.OCRResult{}, ocrErr
}

// missingRecognitionTiers names the reading tiers that are switched off. The
// bare sentinel left an operator with "provider is not configured" and no way
// to tell which of the three to turn on — or that attaching a file carrying its
// own text answers the problem without any provider at all. This stays an
// error rather than a degradation: with no words there is nothing to extract,
// so pretending the block succeeded would only hide the reason.
func (s *Service) missingRecognitionTiers() error {
	var off []string
	if s.worker == nil || !s.worker.Configured() {
		off = append(off, "document worker (DOC_WORKER_URL)")
	}
	if s.ocr == nil || !s.ocr.Configured() {
		off = append(off, "classic OCR (DOCAUTO_OCR_*)")
	}
	if s.vision == nil || !s.vision.Available() {
		off = append(off, "vision model (DOCAUTO_VISION_MODEL)")
	}
	return fmt.Errorf(
		"%w: no reading tier can open this file — %s; enable one, or attach a file that carries its own text (.docx, .xlsx, .csv, .txt)",
		docautodom.ErrProviderNotConfigured, strings.Join(off, ", "))
}

// extractorFor returns the model the extraction pass should use on this run: the
// administrator's stored choice when the resolver is wired, the value the
// environment gave at startup otherwise. It is a method rather than a read of
// the field so the per-run setting has exactly one place to plug into.
//
// A resolver failure is an error, not a nil: a settings row this instance cannot
// read is a broken installation, and running on a model nobody chose would be
// worse than failing the step.
func (s *Service) extractorFor(ctx context.Context) (Extractor, error) {
	if s.providers == nil {
		return s.extractor, nil
	}
	extractor, _, err := s.providers.Extraction(ctx)
	if err != nil {
		return nil, fmt.Errorf("docauto: cannot read the extraction provider settings: %w", err)
	}
	return extractor, nil
}

func (s *Service) extract(ctx context.Context, extractor Extractor, version *docautodom.FormVersion, text string) (Extraction, error) {
	if extractor == nil {
		return Extraction{}, docautodom.ErrProviderNotConfigured
	}
	return extractor.Extract(ctx, version, text)
}

// missingExtractionProvider is the degradation reported when the fields a
// pattern cannot reach have no model to ask either.
func missingExtractionProvider() docautodom.Warning {
	return docautodom.Warning{
		Code: docautodom.WarnExtractionProviderMissing,
		Message: "Часть полей осталась пустой: маскам и правилам они не поддались, " +
			"а модель для извлечения не настроена (Админ → Настройки → Документы).",
	}
}

// extractFields fills the version's fields with the configured strategy. With
// the default auto strategy every field carrying a mask or a search pattern is
// resolved from the recognised text first, and the model is asked only about
// the fields that are still empty — a form whose fields are all covered by
// patterns never calls a model. rules never calls one (the unresolved fields
// stay empty for the required rules to report), llm skips the deterministic
// pass.
func (s *Service) extractFields(ctx context.Context, version *docautodom.FormVersion, text string, strategy docautodom.ExtractionStrategy) (Extraction, error) {
	mode := strategy.EffectiveStrategy()
	if !docautodom.ValidExtractionStrategies[mode] {
		return Extraction{}, fmt.Errorf("%w: unknown extraction strategy %q", docautodom.ErrInvalidInput, mode)
	}
	out := Extraction{
		Values:     make(map[string]string, len(version.Fields)),
		Confidence: make(map[string]float64, len(version.Fields)),
		Evidence:   make(map[string]string, len(version.Fields)),
	}
	var pending []docautodom.Field
	if mode == docautodom.StrategyLLM {
		pending = version.Fields
	} else {
		hits := extractByRules(version.Fields, text)
		for _, f := range version.Fields {
			hit, ok := hits[f.Key]
			if !ok {
				continue
			}
			out.Values[f.Key] = hit.Value
			out.Confidence[f.Key] = 1
			if hit.Evidence != "" {
				out.Evidence[f.Key] = hit.Evidence
			}
		}
		pending = missingFields(version.Fields, hits)
	}
	pending = append(pending, repeatFieldsOf(version.Fields, pending)...)
	if len(pending) == 0 {
		return out, nil
	}
	if mode == docautodom.StrategyRules {
		for _, f := range pending {
			out.Values[f.Key] = ""
			out.Confidence[f.Key] = -1
		}
		return out, nil
	}
	extractor, err := s.extractorFor(ctx)
	if err != nil {
		return Extraction{}, err
	}
	if extractor == nil {
		if mode == docautodom.StrategyLLM {
			// A node explicitly set to extract with a model is not quietly
			// downgraded to rules: the author chose that strategy, and the
			// honest report is that it cannot be honoured.
			return Extraction{}, fmt.Errorf(
				"%w: this block is set to extract with a model, and none is configured (Admin → Settings → Документы)",
				docautodom.ErrProviderNotConfigured)
		}
		// The default strategy asks the model only for what the deterministic
		// pass could not reach. With no model the run still has an answer —
		// every field a mask or a pattern resolved — and the gap rides along as
		// a degradation on the step instead of failing the automation: the
		// reviewer sees the empty fields in the document and the reason beside
		// them in the run history.
		for _, f := range pending {
			out.Values[f.Key] = ""
			out.Confidence[f.Key] = -1
		}
		out.Warnings = append(out.Warnings, missingExtractionProvider())
		return out, nil
	}
	subset := *version
	subset.Fields = pending
	llm, err := s.extract(ctx, extractor, &subset, text)
	if err != nil {
		return Extraction{}, err
	}
	for key, value := range llm.Values {
		out.Values[key] = value
	}
	for key, confidence := range llm.Confidence {
		out.Confidence[key] = confidence
	}
	for key, evidence := range llm.Evidence {
		out.Evidence[key] = evidence
	}
	// A repeat field's value lives in its rows, not in the scalar value map: a
	// single value would be silently written outside the table it belongs to.
	for _, f := range version.Fields {
		if f.Repeat == "" {
			continue
		}
		delete(out.Values, f.Key)
		delete(out.Confidence, f.Key)
		delete(out.Evidence, f.Key)
	}
	out.Rows = llm.Rows
	return out, nil
}

// repeatFieldsOf collects the repeat-group fields a model still has to answer:
// a pattern can resolve one scalar value, not a table's rows, so those fields
// always go to the model even when the rest of the form was resolved by rules.
func repeatFieldsOf(fields []docautodom.Field, pending []docautodom.Field) []docautodom.Field {
	if len(fields) == 0 {
		return nil
	}
	present := make(map[string]bool, len(pending))
	for _, f := range pending {
		present[f.Key] = true
	}
	var extra []docautodom.Field
	for _, f := range fields {
		if f.Repeat == "" || present[f.Key] {
			continue
		}
		extra = append(extra, f)
	}
	return extra
}

// repeatIssues reports a repeating group the scan produced no rows for. It is
// the row-level counterpart of a missing required field: the group's fields are
// checked per row, so an empty group would otherwise pass silently.
func repeatIssues(fields []docautodom.Field, rows map[string][]map[string]string) []docautodom.Issue {
	required := map[string]bool{}
	label := map[string]string{}
	for _, f := range fields {
		if f.Repeat == "" || !f.Required {
			continue
		}
		required[f.Repeat] = true
		if label[f.Repeat] == "" {
			label[f.Repeat] = fieldLabel(f)
		}
	}
	var issues []docautodom.Issue
	for group := range required {
		if len(rows[group]) > 0 {
			continue
		}
		issues = append(issues, docautodom.Issue{
			Field: group, Code: "missing_repeat_rows", Severity: docautodom.SeverityBlocking,
			Message: fmt.Sprintf("Строки группы «%s» не найдены в документе.", label[group]),
		})
	}
	return issues
}

// reviewSummary is the JSON attached to a task when a scan needs a human.
type reviewSummary struct {
	Form     string             `json:"form"`
	Version  int                `json:"version"`
	Status   string             `json:"status"`
	Values   map[string]string  `json:"values"`
	Issues   []docautodom.Issue `json:"issues"`
	Evidence map[string]string  `json:"evidence,omitempty"`
	Document string             `json:"document_id"`
}

// attachReview stores the review summary on the task. It is a file, not a
// comment, so it can be downloaded and compared with the scan next to it.
func (s *Service) attachReview(ctx context.Context, in docautodom.ParseInput, form *docautodom.Form, version *docautodom.FormVersion, doc *docautodom.Document) error {
	summary := reviewSummary{
		Form:     form.Name,
		Version:  version.Version,
		Status:   string(doc.Status),
		Values:   doc.Values,
		Issues:   doc.Issues,
		Evidence: doc.Evidence,
		Document: doc.ID.String(),
	}
	payload, err := json.MarshalIndent(summary, "", "  ")
	if err != nil {
		return fmt.Errorf("docauto: encode review summary: %w", err)
	}
	actorID := in.ActorID
	if _, err := s.files.AttachDocautoArtifact(ctx, in.ProjectID, in.TaskID, actorID, "docauto-review.json", "application/json", payload); err != nil {
		return fmt.Errorf("docauto: attach review summary: %w", err)
	}
	return nil
}

// --- fill ----------------------------------------------------------------------

// FillTaskDocument fills the version the document was parsed against and
// attaches the result to the task. Values are re-validated first: a document
// approved before its values were corrected must not be filled with values the
// rules would now reject.
func (s *Service) FillTaskDocument(ctx context.Context, in docautodom.FillInput) (*docautodom.Document, error) {
	form, err := s.repo.GetForm(ctx, in.ProjectID, in.FormID)
	if err != nil {
		return nil, err
	}
	doc, err := s.fillTarget(ctx, in)
	if err != nil {
		return nil, err
	}
	version, err := s.repo.GetVersion(ctx, form.ID, doc.FormVersionID)
	if err != nil {
		return nil, err
	}
	return s.fillVersion(ctx, in.ProjectID, in.TaskID, in.ActorID, version, doc)
}

// FillDocument fills an already parsed document from the review screen. The
// form version and the task come from the document itself, so a reviewer who
// corrected and approved a document can produce the file without re-running
// the automation.
func (s *Service) FillDocument(ctx context.Context, projectID, documentID, actorID uuid.UUID) (*docautodom.Document, error) {
	doc, err := s.repo.GetDocument(ctx, projectID, documentID)
	if err != nil {
		return nil, err
	}
	if doc.TaskID == nil {
		return nil, fmt.Errorf("%w: the document is not attached to a task", docautodom.ErrInvalidInput)
	}
	version, err := s.repo.GetVersionByID(ctx, doc.FormVersionID)
	if err != nil {
		return nil, err
	}
	return s.fillVersion(ctx, projectID, *doc.TaskID, actorID, version, doc)
}

// fillVersion re-validates the document against its version and renders the
// filled file onto the task.
func (s *Service) fillVersion(ctx context.Context, projectID, taskID, actorID uuid.UUID, version *docautodom.FormVersion, doc *docautodom.Document) (*docautodom.Document, error) {
	doc.Issues = Evaluate(version.Fields, version.Rules, doc.Values, doc.Confidence)
	if doc.HasBlockingIssues() && doc.Status != docautodom.DocumentApproved {
		if err := s.repo.UpdateDocument(ctx, doc); err != nil {
			return nil, err
		}
		return nil, fmt.Errorf("%w: %d blocking issue(s)", docautodom.ErrBlockingIssues, countBlocking(doc.Issues))
	}

	template, err := s.readTemplate(ctx, version)
	if err != nil {
		return nil, err
	}
	filled, err := platformdocauto.Fill(platformdocauto.FillRequest{
		Format:       version.OutputFormat,
		Template:     template,
		JSONTemplate: version.JSONTemplate,
		Fields:       version.Fields,
		Values:       fillValues(version.Fields, doc.Values),
		Repeats:      doc.RepeatRows,
	})
	if err != nil {
		return nil, err
	}
	fileName, contentType := outputSpec(version.OutputFormat)
	att, err := s.files.AttachDocautoArtifact(ctx, projectID, taskID, actorID, fileName, contentType, filled)
	if err != nil {
		return nil, err
	}
	doc.OutputFileID = &att.FileID
	doc.Status = docautodom.DocumentFilled
	if err := s.repo.UpdateDocument(ctx, doc); err != nil {
		return nil, err
	}
	return doc, nil
}

// fillTarget resolves which parsed document to fill: the explicit one, or the
// newest one the parse block produced on the task.
func (s *Service) fillTarget(ctx context.Context, in docautodom.FillInput) (*docautodom.Document, error) {
	if in.DocumentID != nil {
		return s.repo.GetDocument(ctx, in.ProjectID, *in.DocumentID)
	}
	return s.repo.LatestDocumentForTask(ctx, in.ProjectID, in.TaskID)
}

func (s *Service) readTemplate(ctx context.Context, version *docautodom.FormVersion) ([]byte, error) {
	if !version.OutputFormat.NeedsTemplate() {
		return nil, nil
	}
	if version.TemplateFileID == nil {
		return nil, docautodom.ErrTemplateMissing
	}
	reader, _, err := s.files.OpenDocautoArtifact(ctx, *version.TemplateFileID)
	if err != nil {
		return nil, err
	}
	defer reader.Close()
	data, err := io.ReadAll(io.LimitReader(reader, maxTemplateBytes+1))
	if err != nil {
		return nil, fmt.Errorf("docauto: read template: %w", err)
	}
	if len(data) > maxTemplateBytes {
		return nil, fmt.Errorf("%w: the template exceeds %d bytes", docautodom.ErrInvalidInput, maxTemplateBytes)
	}
	return data, nil
}

func countBlocking(issues []docautodom.Issue) int {
	n := 0
	for _, is := range issues {
		if is.EffectiveSeverity() == docautodom.SeverityBlocking {
			n++
		}
	}
	return n
}

// --- review --------------------------------------------------------------------

// ApproveDocument marks a document reviewed. Approving a document that still
// has blocking issues requires a reason: the decision is recorded in the issue
// list and stamped with who approved it and when, so an override never looks
// like a clean parse.
func (s *Service) ApproveDocument(ctx context.Context, projectID, documentID, actorID uuid.UUID, overrideReason string) (*docautodom.Document, error) {
	doc, err := s.repo.GetDocument(ctx, projectID, documentID)
	if err != nil {
		return nil, err
	}
	if doc.HasBlockingIssues() {
		reason := strings.TrimSpace(overrideReason)
		if reason == "" {
			return nil, docautodom.ErrOverrideReasonRequired
		}
		doc.Issues = append(doc.Issues, docautodom.Issue{
			Code:     "manual_override",
			Severity: docautodom.SeverityWarning,
			Message:  "Документ подтверждён вручную, несмотря на замечания: " + reason,
		})
	}
	now := time.Now()
	doc.Status = docautodom.DocumentApproved
	doc.ApprovedBy = &actorID
	doc.ApprovedAt = &now
	if err := s.repo.UpdateDocument(ctx, doc); err != nil {
		return nil, err
	}
	return doc, nil
}

// UpdateDocumentValues applies corrected values and re-validates. A corrected
// field loses its original extraction confidence — a human typed it — and the
// document needs approval again if the corrections introduce blocking issues.
func (s *Service) UpdateDocumentValues(ctx context.Context, projectID, documentID uuid.UUID, values map[string]string) (*docautodom.Document, error) {
	doc, err := s.repo.GetDocument(ctx, projectID, documentID)
	if err != nil {
		return nil, err
	}
	version, err := s.repo.GetVersionByID(ctx, doc.FormVersionID)
	if err != nil {
		return nil, err
	}
	known := make(map[string]bool, len(version.Fields))
	for _, f := range version.Fields {
		known[f.Key] = true
	}
	if doc.Values == nil {
		doc.Values = map[string]string{}
	}
	for key, value := range values {
		if !known[key] {
			return nil, fmt.Errorf("%w: field %q is not part of form version %d", docautodom.ErrInvalidInput, key, version.Version)
		}
		doc.Values[key] = strings.TrimSpace(value)
		delete(doc.Confidence, key)
	}
	// A mask formats what the reviewer typed as well as what the model read,
	// so "а111аа777" saved from the review screen still reaches the template
	// as "А 111 АА 777".
	normalized, maskIssues := normalizeValues(version.Fields, doc.Values)
	doc.Values = normalized
	doc.Issues = append(maskIssues, Evaluate(version.Fields, version.Rules, doc.Values, doc.Confidence)...)
	sortIssues(doc.Issues)
	doc.Status = docautodom.DocumentParsed
	if doc.HasBlockingIssues() {
		doc.Status = docautodom.DocumentReviewRequired
	}
	if err := s.repo.UpdateDocument(ctx, doc); err != nil {
		return nil, err
	}
	return doc, nil
}
