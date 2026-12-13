package docauto

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/google/uuid"

	attachmentdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/attachment"
	docautodom "github.com/InterstormPRO/interstorm/services/api/internal/domain/docauto"
	platformdocauto "github.com/InterstormPRO/interstorm/services/api/internal/platform/docauto"
	"github.com/InterstormPRO/interstorm/services/api/internal/platform/docworker"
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
	rd, err := s.recogniseSource(ctx, attachment, data)
	if err != nil {
		return nil, err
	}
	extraction, err := s.extractFields(ctx, version, rd.result.Text, in.Strategy)
	if err != nil {
		return nil, err
	}
	// The second half of the escalation: the thresholds judged what the engine said
	// about its own reading, and this judges what the form says about it. It runs
	// before the values are normalised, because a re-read that filled more fields has
	// to be the answer the document is built from.
	extraction = s.escalateOnCoverage(ctx, version, in.Strategy, &rd, extraction)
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
		SourceText: rd.result.Text,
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
	// after the write and read back by the automation engine for the step. The
	// reading notices come first because they describe the earlier half of the run,
	// and a reviewer reading the list top to bottom sees the reason before the
	// consequence: a field left empty by a model is clearer once the tier that
	// half-read the scan is named.
	doc.Warnings = append(rd.notices(), extraction.Warnings...)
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
func (s *Service) recogniseSource(ctx context.Context, src *attachmentFile, data []byte) (reading, error) {
	if s.digital != nil && s.digital.Digital(src.FileName, src.ContentType) {
		text, status := s.digital.Extract(ctx, src.FileName, src.ContentType, data)
		if strings.TrimSpace(text) == "" {
			return reading{}, fmt.Errorf("%w: %s carries no readable text (extraction status %q)",
				docautodom.ErrProviderFailed, src.FileName, status)
		}
		// There are no word boxes here, so the markup editor keeps its
		// structural view; the extracted values still come from the text. And there
		// is no chain to escalate along: no engine was used, so no engine can be
		// asked for a better answer.
		return reading{result: platformdocauto.OCRResult{Text: text, Pages: 1}}, nil
	}
	return s.recogniseWithEscalation(ctx, data, src.ContentType)
}

// reading is what the recognition step hands the rest of the parse: the text with its
// boxes, the chain that produced it, and how far along that chain the run got.
//
// The chain travels with the answer because the parse later asks a question the reader
// itself cannot answer: when the fields come out too empty, is there a tier left to
// dial? A run that stopped at the worker because the worker spoke is not the run that
// stopped there because nothing else is switched on, and only the first one has a
// repeat worth paying for.
type reading struct {
	result platformdocauto.OCRResult
	// chain is nil for a file that carries its own text.
	chain *readingTiers
	// used is the index in the chain of the tier whose text is in hand.
	used int
	// repeats counts how often this step re-read the paper past the first tier that
	// spoke. It is a counter rather than a flag because both gates ask the same
	// question — is a tier still ahead? — and the answer must cost the installation
	// one repeat in total, not one per gate.
	repeats int
	// reasons tells, in the order they happened, what made this run read the paper
	// more than once. They ride as one notice rather than several: three lines saying
	// "escalated" read like a counter that broke, and one sentence names both tiers.
	reasons []string
}

// notices is the run's reading report: the tiers that were in the chain and could not
// take part, and one escalation line telling what the thresholds or the form complained
// about. Both are computed when asked rather than when they happen, so a tier that
// failed during the repeat is not missing from the notice.
func (r reading) notices() []docautodom.Warning {
	var out []docautodom.Warning
	if r.chain != nil {
		out = append(out, tierWarnings(r.chain.degraded)...)
	}
	if len(r.reasons) > 0 {
		out = append(out, docautodom.Warning{
			Code: docautodom.WarnRecognitionEscalated,
			Message: "Скан читался не в один проход: " + strings.Join(r.reasons, "; ") +
				". Значения стоит сверить с документом.",
		})
	}
	return out
}

// askNext dials the tier after the one that answered and moves the run onto it,
// reporting whether a better reading arrived. It is one tier per call, and the run's
// own counter is what keeps the step's budget: a caller that cannot see the chain must
// still be unable to spend two repeats.
func (r *reading) askNext() bool {
	if r.chain == nil || r.used+1 >= len(r.chain.steps) {
		return false
	}
	r.used++
	res, ok := r.chain.steps[r.used].read()
	if !ok {
		return false
	}
	r.result = res
	r.repeats++
	return true
}

// nextName is the tier askNext would dial, empty when the chain has nothing left. The
// escalation notice needs it either way: "the next tier gave no text" and "there was no
// next tier" are different things for an administrator to hear.
func (r reading) nextName() string {
	if r.chain == nil || r.used+1 >= len(r.chain.steps) {
		return ""
	}
	return r.chain.steps[r.used+1].name
}

// The three tier names are what an operator reads in a failure or a degradation
// notice, and they have to match the words on the settings page or the sentence
// sends them looking for something that is not there.
const (
	tierNameWorker = "document worker"
	tierNameOCR    = "classic OCR"
	tierNameVision = "vision model"
)

// tierLabel names a tier and where it is set: the variables for a tier that follows
// the environment, the settings page for one the administrator points themselves.
// "OCR is not configured" on its own is not actionable on an installation that has
// both kinds of tier.
func tierLabel(name, vars, source string) string {
	if source == docautodom.ProviderSourceEnv {
		return name + " (" + vars + ")"
	}
	return name + " (Settings → Documents)"
}

// readingTiers is one run's chain: the clients to call in order of cost, and the
// reasons the tiers not in it are absent.
//
// The lists are kept apart because each has its own answer. off is a choice the
// administrator made, and mentioning it in a warning would call a decision a problem.
// absent is a tier switched on with nothing to call — it belongs in the failure text,
// and only the ones the panel itself configured are worth a notice on a run that read
// the file anyway, because an 'env' tier nobody ever set up is the ordinary state of
// an installation that does not use that engine. failedNames/failures are filled while
// the chain runs, for a tier that was asked and did not answer; the error is kept next
// to the name so the sentinel it carries still answers errors.Is.
type readingTiers struct {
	worker   Recognizer
	ocr      Recognizer
	vision   Transcriber
	off      []string
	absent   []string
	degraded []string
	// failedNames is in chain order, parallel to failures.
	failedNames []string
	failures    []error
	// cfg is the same resolution's thresholds, so the chain and the gate that judges
	// its readings come from one place and cannot drift apart.
	cfg docautodom.RecognitionConfig
	// steps is the chain in the order a run tries it, filled by
	// recogniseWithEscalation. It is a list rather than three if-blocks because an
	// escalation has to be able to ask "who is after this one".
	steps []readingStep
}

// readingStep is one tier as the chain can dial it: the name an operator reads in a
// notice, and a closure that returns the tier's text or records why it did not.
type readingStep struct {
	name string
	read func() (platformdocauto.OCRResult, bool)
}

// fail records that a tier was called and returned an error: it was in the chain, it
// could not take part, and a run that read the file through a later tier says so as
// tier_unavailable rather than looking like an installation that never had it.
func (t *readingTiers) fail(name string, err error) {
	t.failedNames = append(t.failedNames, name)
	t.failures = append(t.failures, err)
	t.degraded = append(t.degraded, name+": "+err.Error())
}

// empty records a tier that answered fine and found no words. The chain goes on, but no
// degradation is reported: an unreadable-looking scan is what the next tier exists for,
// and warning on every blank page would train the operator to ignore the notice.
func (t *readingTiers) empty(name string) {
	t.failedNames = append(t.failedNames, name)
	t.failures = append(t.failures, fmt.Errorf("%s: %w: returned no text", name, docautodom.ErrProviderFailed))
}

// recognitionFor resolves the reading tiers for one run.
//
// The row is read per step and the clients are rebuilt every time, deliberately: a
// settings change the superadmin just saved has to apply to the next automation
// rather than after a restart, and construction costs three structs and opens nothing
// — the first byte goes out when a tier is actually asked to read a scan. Caching it
// on the Service would trade that for a page whose saves arrive late.
//
// Without a resolver the chain is exactly what bootstrap built from the environment,
// which is what an installation whose row never named a tier has.
func (s *Service) recognitionFor(ctx context.Context) (readingTiers, error) {
	tiers := readingTiers{}
	if s.recognition == nil {
		// The environment's clients are the whole story here: nothing was switched
		// off by hand, so an unusable tier is absent rather than declined, and it is
		// never reported as a degradation of a run that read its file.
		tiers.worker, tiers.ocr, tiers.vision = s.worker, s.ocr, s.vision
		if !recognizerReady(s.worker) {
			tiers.worker = nil
			tiers.absent = append(tiers.absent, tierLabel(tierNameWorker, "DOC_WORKER_URL", docautodom.ProviderSourceEnv))
		}
		if !recognizerReady(s.ocr) {
			tiers.ocr = nil
			tiers.absent = append(tiers.absent, tierLabel(tierNameOCR, "DOCAUTO_OCR_*", docautodom.ProviderSourceEnv))
		}
		if !transcriberReady(s.vision) {
			tiers.vision = nil
			tiers.absent = append(tiers.absent, tierLabel(tierNameVision, "DOCAUTO_VISION_MODEL", docautodom.ProviderSourceEnv))
		}
		return tiers, nil
	}
	cfg, err := s.recognition.Recognition(ctx)
	if err != nil {
		return readingTiers{}, fmt.Errorf("docauto: cannot read the recognition provider settings: %w", err)
	}
	tiers.cfg = cfg

	// The three states are the predicates the settings page paints its dots with, so
	// a tier the page calls ready is a tier this run calls, and one it calls
	// incomplete is one this run skips for the reason already shown on screen.
	switch {
	case docautodom.TierOff(cfg.WorkerSource):
		tiers.off = append(tiers.off, tierNameWorker)
	case workerTierState(cfg) != docautodom.TierStateReady:
		label := tierLabel(tierNameWorker, "DOC_WORKER_URL", cfg.WorkerSource)
		tiers.absent = append(tiers.absent, label)
		// Same rule as the two paid tiers: an 'env' worker on an installation that
		// has no DOC_WORKER_URL is not a degradation, it is a deployment that reads
		// its scans elsewhere.
		if cfg.WorkerSource != docautodom.ProviderSourceEnv {
			tiers.degraded = append(tiers.degraded, label)
		}
	default:
		tiers.worker = docworker.New(docworker.Config{
			BaseURL: cfg.WorkerURL, Token: cfg.WorkerToken, Timeout: cfg.WorkerTimeout,
		})
	}
	switch {
	case docautodom.TierOff(cfg.OCRSource):
		tiers.off = append(tiers.off, tierNameOCR)
	case ocrTierState(cfg) != docautodom.TierStateReady:
		label := tierLabel(tierNameOCR, "DOCAUTO_OCR_*", cfg.OCRSource)
		tiers.absent = append(tiers.absent, label)
		// An 'env' OCR engine with no key is the usual state of an installation that
		// reads its scans locally, so only a tier configured on this page degrades a
		// successful run by being unusable.
		if cfg.OCRSource != docautodom.ProviderSourceEnv {
			tiers.degraded = append(tiers.degraded, label)
		}
	default:
		tiers.ocr = platformdocauto.NewYandexRecognizer(platformdocauto.YandexConfig{
			Endpoint: cfg.OCREndpoint, APIKey: cfg.OCRAPIKey, FolderID: cfg.OCRFolderID,
			Model: cfg.OCRModel, Timeout: cfg.OCRTimeout,
		})
	}
	switch {
	case docautodom.TierOff(cfg.VisionSource):
		tiers.off = append(tiers.off, tierNameVision)
	case visionTierState(cfg) != docautodom.TierStateReady:
		label := tierLabel(tierNameVision, "DOCAUTO_VISION_MODEL", cfg.VisionSource)
		tiers.absent = append(tiers.absent, label)
		if cfg.VisionSource != docautodom.ProviderSourceEnv {
			tiers.degraded = append(tiers.degraded, label)
		}
	default:
		tiers.vision = platformdocauto.NewVisionClient(platformdocauto.VisionConfig{
			BaseURL: cfg.VisionBaseURL, APIKey: cfg.VisionAPIKey, Model: cfg.VisionModel, Timeout: cfg.VisionTimeout,
		})
	}
	return tiers, nil
}

func recognizerReady(r Recognizer) bool { return r != nil && r.Configured() }

func transcriberReady(t Transcriber) bool { return t != nil && t.Available() }

// recogniseWithEscalation reads the scan through the tiers in order of cost: the
// document worker first (local, level it and run Tesseract), then the paid classic OCR
// engine, then the vision model for images. A tier that returns text ends the chain —
// unless its own numbers say that text is not to be trusted and a tier is still ahead,
// in which case that one tier is asked, and the run stops there whatever it answered.
//
// A tier switched off is not in the chain at all. A tier that is in it and cannot
// answer does not fail the step: the next one is asked, and a run that read the
// file anyway carries a tier_unavailable notice naming the tier — otherwise a
// document that stopped being read locally because the container died looks
// exactly like one that was always read in the cloud. Only "nobody found text" is
// an error, and that sentence lists every tier with the reason it did not read.
//
// This gate only has numbers to work with when the settings row named them, so an
// installation that never opened the panel stops at the first tier that spoke: no
// thresholds of its own, no second call to a paid engine nobody asked to escalate. The
// coverage half below is driven by the form instead, which every form has always had.
//
// A PDF is never sent to the vision model: rendering pages to images is out of
// this slice, and sending the PDF file itself would be rejected by every vision
// endpoint.
func (s *Service) recogniseWithEscalation(ctx context.Context, data []byte, contentType string) (reading, error) {
	tiers, err := s.recognitionFor(ctx)
	if err != nil {
		return reading{}, err
	}

	// step wraps one classic recogniser: it returns the tier's text and records what
	// it answered on the run's chain. It closes over tiers rather than taking a copy,
	// because the lists it fills are what the notices and the failure sentence are
	// built from — and because an escalation calls it after the loop has moved on.
	step := func(name string, recognize func() (platformdocauto.OCRResult, error)) readingStep {
		return readingStep{name: name, read: func() (platformdocauto.OCRResult, bool) {
			res, err := recognize()
			switch {
			case err != nil:
				tiers.fail(name, err)
				return platformdocauto.OCRResult{}, false
			case strings.TrimSpace(res.Text) == "":
				tiers.empty(name)
				return platformdocauto.OCRResult{}, false
			default:
				return res, true
			}
		}}
	}

	if tiers.worker != nil {
		tiers.steps = append(tiers.steps, step(tierNameWorker, func() (platformdocauto.OCRResult, error) {
			return tiers.worker.Recognize(ctx, data, contentType)
		}))
	}
	if tiers.ocr != nil {
		tiers.steps = append(tiers.steps, step(tierNameOCR, func() (platformdocauto.OCRResult, error) {
			return tiers.ocr.Recognize(ctx, data, contentType)
		}))
	}
	if isImageContentType(contentType) && tiers.vision != nil {
		// A transcription has no boxes and no confidence of its own, so it answers
		// the same question in its own shape: text, or the reason there is none.
		tiers.steps = append(tiers.steps, readingStep{name: tierNameVision, read: func() (platformdocauto.OCRResult, bool) {
			text, err := tiers.vision.Transcribe(ctx, data, contentType)
			switch {
			case err != nil:
				tiers.fail(tierNameVision, err)
			case strings.TrimSpace(text) != "":
				return platformdocauto.OCRResult{Text: text, Pages: 1}, true
			}
			return platformdocauto.OCRResult{}, false
		}})
	}

	for i, st := range tiers.steps {
		res, ok := st.read()
		if !ok {
			continue
		}
		rd := reading{result: res, chain: &tiers, used: i}
		if tiers.cfg.Accepts(readingStats(res)) {
			return rd, nil
		}
		// The words are on the page and the engine's own numbers say they are not to
		// be trusted. One tier further, once: the more expensive reader is being paid
		// for because it reads worse paper, and if it reads no better, the run still
		// has an answer to put in front of a reviewer — with the notice saying so.
		if next := rd.nextName(); next == "" {
			rd.reasons = append(rd.reasons, fmt.Sprintf(
				"ярус «%s» прочитал ниже порогов качества, других включённых ярусов нет", st.name))
		} else if rd.askNext() {
			rd.reasons = append(rd.reasons, fmt.Sprintf(
				"ярус «%s» прочитал ниже порогов качества, скан перечитал ярус «%s»", st.name, next))
		} else {
			rd.reasons = append(rd.reasons, fmt.Sprintf(
				"ярус «%s» прочитал ниже порогов качества, ярус «%s» текста не дал", st.name, next))
		}
		return rd, nil
	}
	return reading{}, tiers.noReading()
}

// readingStats measures one tier's answer the way the gate reads it. The domain owns the
// thresholds and the arithmetic (RecognitionConfig.Accepts), so all this does is turn the
// provider's words into the numbers it asks for:
//
//   - the per-word scores, where a negative is that provider's way of saying it reports
//     none — Yandex OCR answers with -1 and a vision model answers with no words at all;
//   - the word count, taken from the text when there are no boxes, because eight words a
//     model transcribed are eight words and treating them as none would escalate every
//     vision reading to a tier that cannot read better.
func readingStats(res platformdocauto.OCRResult) docautodom.ReadingStats {
	confidences := make([]float64, len(res.Words))
	for i, w := range res.Words {
		confidences[i] = w.Confidence
	}
	words := len(res.Words)
	if words == 0 {
		words = len(strings.Fields(res.Text))
	}
	return docautodom.ReadingStatsOf(words, confidences)
}

// escalateOnCoverage is the escalation the thresholds cannot see: a scan can score well
// by every number an engine reports and still be the wrong paper, and the fields that
// stayed empty are the measurement that says so. One repeat, one tier further along the
// chain, and the answer that filled more fields wins — a re-read that filled fewer is
// not an improvement anyone could defend to a reviewer.
//
// Three runs are not in this branch at all. A rules-only strategy leaves the fields no
// mask reached empty on purpose, so an empty form is the strategy answering rather than
// a scan read badly; a run whose extraction model is missing would pay for a second read
// of the paper and get the same blanks back from it; and a step whose quality gate already
// sent it one tier further has spent its repeat — the empty fields are then the same bad
// scan counted twice, and a third engine on one page is how an unreadable scan ends up
// costing three calls to say the same thing.
func (s *Service) escalateOnCoverage(
	ctx context.Context,
	version *docautodom.FormVersion,
	strategy docautodom.ExtractionStrategy,
	rd *reading,
	extraction Extraction,
) Extraction {
	if rd.chain == nil || strategy.EffectiveStrategy() == docautodom.StrategyRules || rd.repeats > 0 {
		return extraction
	}
	for _, w := range extraction.Warnings {
		if w.Code == docautodom.WarnExtractionProviderMissing {
			return extraction
		}
	}
	filled, total := filledSingleFields(version.Fields, extraction.Values)
	threshold := version.EffectiveCoverageThreshold()
	// total == 0 is a form of nothing but repeating groups: there is no single-field
	// answer to be short of, so 100 % of nothing is a full form here.
	if total == 0 || filled*100/total >= threshold {
		return extraction
	}
	asked := rd.nextName()
	if asked == "" {
		return extraction
	}
	// A variant is its text and its values together, so the pair is what gets set aside
	// here and put back below if the repeat turns out to be the worse one: a document of
	// the first answer sitting on the second tier's words would show a reviewer values
	// they cannot find in the text the verification block prints beside them.
	first, firstUsed := rd.result, rd.used
	if !rd.askNext() {
		rd.result, rd.used = first, firstUsed
		return extraction
	}
	alt, err := s.extractFields(ctx, version, rd.result.Text, strategy)
	if err != nil {
		// The first answer stands. A re-read that cannot be extracted is not a
		// reason to lose the document the run already had.
		rd.result, rd.used = first, firstUsed
		rd.reasons = append(rd.reasons, fmt.Sprintf(
			"полей заполнено %d из %d (порог %d %%), перечитывание ярусом «%s» не дало значений",
			filled, total, threshold, asked))
		return extraction
	}
	altFilled, _ := filledSingleFields(version.Fields, alt.Values)
	if altFilled > filled {
		rd.reasons = append(rd.reasons, fmt.Sprintf(
			"полей заполнено %d из %d (порог %d %%), перечитывание ярусом «%s» дало %d",
			filled, total, threshold, asked, altFilled))
		return alt
	}
	rd.result, rd.used = first, firstUsed
	rd.reasons = append(rd.reasons, fmt.Sprintf(
		"полей заполнено %d из %d (порог %d %%), перечитывание ярусом «%s» дало %d — оставлен первый вариант",
		filled, total, threshold, asked, altFilled))
	return extraction
}

// filledSingleFields counts the form's non-repeating fields that came out with a value.
//
// Repeating groups are out of both sides of the fraction deliberately: a group is one
// answer whose row count the model decides, so a scan whose table came out empty would
// pull the percentage down for a shape of question no single field can be short of. The
// denominator is the same list the run wrote values for, which is what makes the
// threshold the panel shows next to a form mean what it says.
func filledSingleFields(fields []docautodom.Field, values map[string]string) (filled, total int) {
	for _, f := range fields {
		if f.Repeat != "" {
			continue
		}
		total++
		if strings.TrimSpace(values[f.Key]) != "" {
			filled++
		}
	}
	return filled, total
}

// tierWarnings turns the run's degraded tiers into notices. They only ever travel
// with a reading that succeeded: when nothing read the file the step fails, and the
// error already says which tier did what.
func tierWarnings(degraded []string) []docautodom.Warning {
	var warnings []docautodom.Warning
	for _, reason := range degraded {
		warnings = append(warnings, docautodom.Warning{
			Code: docautodom.WarnTierUnavailable,
			Message: "Ярус распознавания «" + reason + "» был включён, но не дал текст — " +
				"скан прочитал другой ярус. Проверьте контейнер, ключ или эндпоинт этого яруса.",
		})
	}
	return warnings
}

// noReading says that this run could not turn the file into words. Every list belongs
// in one sentence, because the fix differs per list: a tier switched off is a click on
// the settings page, a tier that cannot be called is a variable or a key, a tier that
// failed is a service to restart. The bare sentinel left an operator with "provider is
// not configured" and no way to tell which of the three to turn on — or that attaching
// a file carrying its own text answers the problem without any provider at all. This
// stays an error rather than a degradation: with no words there is nothing to extract,
// so pretending the block succeeded would only hide the reason.
func (t readingTiers) noReading() error {
	var parts []string
	if len(t.off) > 0 {
		parts = append(parts, "switched off: "+strings.Join(t.off, ", "))
	}
	if len(t.absent) > 0 {
		parts = append(parts, "cannot be called: "+strings.Join(t.absent, ", "))
	}
	state := ""
	if len(parts) > 0 {
		state = " — " + strings.Join(parts, "; ")
	}
	// The failure of the last tier that actually ran is the report an operator can act
	// on: it names a service to restart or a quota to check, while "no tier is
	// configured" only says the engine was never set up. Wrapping it keeps its
	// sentinel answering errors.Is at the call site the run history reads.
	if len(t.failures) > 0 {
		return fmt.Errorf("%w: no reading tier produced text%s; enable another tier, or attach a file that carries its own text (.docx, .xlsx, .csv, .txt)",
			t.failures[len(t.failures)-1], state)
	}
	return fmt.Errorf(
		"%w: no reading tier can open this file%s; enable one, or attach a file that carries its own text (.docx, .xlsx, .csv, .txt)",
		docautodom.ErrProviderNotConfigured, state)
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
