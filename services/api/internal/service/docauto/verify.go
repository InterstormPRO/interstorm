package docauto

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"regexp"
	"strings"
	"time"
	"unicode"

	"github.com/google/uuid"

	docautodom "github.com/InterstormPRO/interstorm/services/api/internal/domain/docauto"
	platformdocauto "github.com/InterstormPRO/interstorm/services/api/internal/platform/docauto"
)

// placeholderRE finds a {{token}} that survived filling: the file then shows
// the placeholder where a value belongs.
var placeholderRE = regexp.MustCompile(`\{\{[^{}\r\n]{1,80}\}\}`)

// cyrillicLookalikes folds the Latin letters OCR and keyboards swap for the
// Cyrillic ones. Both sides of a comparison go through it, so a value typed
// with a Latin "A" still matches a scan that read the Cyrillic "А".
var cyrillicLookalikes = strings.NewReplacer(
	"a", "а", "b", "в", "c", "с", "e", "е", "h", "н", "k", "к",
	"m", "м", "o", "о", "p", "р", "t", "т", "x", "х", "y", "у",
)

// --- verification ---------------------------------------------------------------

// VerifyTaskDocument verifies the newest filled document on the task (or the
// one the block pinned).
func (s *Service) VerifyTaskDocument(ctx context.Context, in docautodom.VerifyInput) (*docautodom.Document, error) {
	doc, err := s.fillTarget(ctx, docautodom.FillInput{
		ProjectID:  in.ProjectID,
		TaskID:     in.TaskID,
		DocumentID: in.DocumentID,
	})
	if err != nil {
		return nil, err
	}
	return s.verifyDocument(ctx, in.ProjectID, in.TaskID, in.ActorID, doc)
}

// VerifyDocument re-runs the check from the review screen: a reviewer who
// corrected a value and re-filled the document can verify it without waiting
// for the automation to run again.
func (s *Service) VerifyDocument(ctx context.Context, projectID, documentID, actorID uuid.UUID) (*docautodom.Document, error) {
	doc, err := s.repo.GetDocument(ctx, projectID, documentID)
	if err != nil {
		return nil, err
	}
	if doc.TaskID == nil {
		return nil, fmt.Errorf("%w: the document is not attached to a task", docautodom.ErrInvalidInput)
	}
	return s.verifyDocument(ctx, projectID, *doc.TaskID, actorID, doc)
}

// verifyDocument compares the filled file with the values the form holds and
// the document's values with the recognised scan text, records the findings on
// the document and attaches the JSON record plus, when something disagreed,
// the протокол разногласий.
func (s *Service) verifyDocument(ctx context.Context, projectID, taskID, actorID uuid.UUID, doc *docautodom.Document) (*docautodom.Document, error) {
	if doc.OutputFileID == nil {
		return nil, fmt.Errorf("%w: run the fill block first", docautodom.ErrNotFilled)
	}
	version, err := s.repo.GetVersionByID(ctx, doc.FormVersionID)
	if err != nil {
		return nil, err
	}
	filled, err := s.readArtifact(ctx, *doc.OutputFileID)
	if err != nil {
		return nil, err
	}
	documentText, err := platformdocauto.ExtractText(version.OutputFormat, filled)
	if err != nil {
		return nil, err
	}

	doc.Disagreements = CompareDocument(version.Fields, doc.Values, doc.SourceText, documentText)
	now := time.Now()
	doc.VerifiedAt = &now
	// A clean check hands the document back to "filled": it may have been
	// disputed, corrected and verified again.
	if doc.HasDisagreements() {
		doc.Status = docautodom.DocumentDisputed
	} else {
		doc.Status = docautodom.DocumentFilled
	}
	if err := s.repo.UpdateDocument(ctx, doc); err != nil {
		return nil, err
	}
	if err := s.attachVerification(ctx, projectID, taskID, actorID, doc, version, now); err != nil {
		return nil, err
	}
	return doc, nil
}

// readArtifact loads the filled file the fill block attached.
func (s *Service) readArtifact(ctx context.Context, fileID uuid.UUID) ([]byte, error) {
	reader, _, err := s.files.OpenDocautoArtifact(ctx, fileID)
	if err != nil {
		return nil, err
	}
	defer reader.Close()
	data, err := io.ReadAll(io.LimitReader(reader, maxTemplateBytes+1))
	if err != nil {
		return nil, fmt.Errorf("docauto: read filled document: %w", err)
	}
	if len(data) > maxTemplateBytes {
		return nil, fmt.Errorf("%w: the filled document exceeds %d bytes", docautodom.ErrInvalidInput, maxTemplateBytes)
	}
	return data, nil
}

// verificationReport is the JSON record attached to the task on every check,
// clean or not. It keeps the values it looked at, so a later reader can tell
// "nothing to check" from "checked and equal".
type verificationReport struct {
	Document      string                    `json:"document_id"`
	FormVersion   int                       `json:"form_version"`
	TaskID        string                    `json:"task_id"`
	OutputFileID  string                    `json:"output_file_id"`
	CheckedAt     time.Time                 `json:"checked_at"`
	SourceChecked bool                      `json:"source_checked"`
	Values        map[string]string         `json:"values"`
	Disagreements []docautodom.Disagreement `json:"disagreements"`
}

func (s *Service) attachVerification(ctx context.Context, projectID, taskID, actorID uuid.UUID, doc *docautodom.Document, version *docautodom.FormVersion, at time.Time) error {
	formName := ""
	if form, err := s.repo.GetForm(ctx, projectID, version.FormID); err == nil {
		formName = form.Name
	}
	report := verificationReport{
		Document:      doc.ID.String(),
		FormVersion:   version.Version,
		TaskID:        taskID.String(),
		CheckedAt:     at,
		SourceChecked: strings.TrimSpace(doc.SourceText) != "",
		Values:        doc.Values,
		Disagreements: doc.Disagreements,
	}
	if doc.OutputFileID != nil {
		report.OutputFileID = doc.OutputFileID.String()
	}
	payload, err := json.MarshalIndent(report, "", "  ")
	if err != nil {
		return fmt.Errorf("docauto: encode verification report: %w", err)
	}
	if _, err := s.files.AttachDocautoArtifact(ctx, projectID, taskID, actorID,
		platformdocauto.VerificationFileName, "application/json", payload); err != nil {
		return fmt.Errorf("docauto: attach verification report: %w", err)
	}
	if !doc.HasDisagreements() {
		return nil
	}

	rows := make([]platformdocauto.ReportRow, 0, len(doc.Disagreements))
	for _, dis := range doc.Disagreements {
		rows = append(rows, platformdocauto.ReportRow{
			Field:   disagreementFieldName(version.Fields, dis),
			Value:   dis.Value,
			Problem: dis.Message,
		})
	}
	header := []string{
		"Форма: " + formName + fmt.Sprintf(" (версия %d)", version.Version),
		"Проверено: " + platformdocauto.ReportCheckedAt(at),
		fmt.Sprintf("Расхождений: %d", len(doc.Disagreements)),
	}
	footer := "Документ заполнен, но требует ручной сверки: значения из протокола либо отсутствуют " +
		"в распознанном тексте скана, либо не попали в заполненный файл."
	protocol, err := platformdocauto.BuildReportDOCX(platformdocauto.ReportTitle, header, rows, footer)
	if err != nil {
		return err
	}
	if _, err := s.files.AttachDocautoArtifact(ctx, projectID, taskID, actorID,
		platformdocauto.ReportFileName, templateContentType(docautodom.FormatDOCX), protocol); err != nil {
		return fmt.Errorf("docauto: attach disagreement protocol: %w", err)
	}
	return nil
}

// --- the check itself -------------------------------------------------------------

// CompareDocument checks a document's values against the recognised scan text
// and the text of the filled file. It is the deterministic half of the
// verification block: a value must occur in the scan (it was read from there)
// and must occur in the file (the fill actually wrote it). Leftover
// placeholders are reported on their own, since a file full of {{tokens}} is
// broken whatever the values say.
func CompareDocument(fields []docautodom.Field, values map[string]string, sourceText, documentText string) []docautodom.Disagreement {
	source := normalizeMatchText(sourceText)
	document := normalizeMatchText(documentText)
	out := []docautodom.Disagreement{}
	for _, f := range fields {
		value := strings.TrimSpace(values[f.Key])
		if value == "" {
			if f.Required {
				out = append(out, docautodom.Disagreement{
					Field:    f.Key,
					Label:    f.Label,
					Code:     docautodom.DisagreementMissingValue,
					Severity: docautodom.SeverityWarning,
					Message:  "обязательное поле пустое — сверять со сканом нечего",
				})
			}
			continue
		}
		needle := normalizeMatchText(value)
		if source != "" && !strings.Contains(source, needle) {
			out = append(out, docautodom.Disagreement{
				Field:   f.Key,
				Label:   f.Label,
				Code:    docautodom.DisagreementNotInSource,
				Value:   value,
				Message: "значение отсутствует в распознанном тексте скана",
			})
		}
		if document != "" && !strings.Contains(document, needle) {
			out = append(out, docautodom.Disagreement{
				Field:   f.Key,
				Label:   f.Label,
				Code:    docautodom.DisagreementNotInDocument,
				Value:   value,
				Message: "значение не попало в заполненный документ",
			})
		}
	}
	seen := map[string]bool{}
	for _, token := range placeholderRE.FindAllString(documentText, -1) {
		if seen[token] {
			continue
		}
		seen[token] = true
		out = append(out, docautodom.Disagreement{
			Field:   strings.Trim(token, "{} "),
			Code:    docautodom.DisagreementPlaceholderLeft,
			Value:   token,
			Message: "подстановка осталась в документе незаполненной",
		})
	}
	return out
}

// normalizeMatchText folds what OCR and templates introduce: case, spacing (a
// value wrapped onto the next line), and Latin/Cyrillic lookalike letters.
func normalizeMatchText(s string) string {
	if s == "" {
		return ""
	}
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		if unicode.IsSpace(r) {
			continue
		}
		b.WriteString(cyrillicLookalikes.Replace(string(unicode.ToLower(r))))
	}
	return b.String()
}

// disagreementFieldName picks what the protocol prints in the field column:
// the human label when the form has one, the key otherwise.
func disagreementFieldName(fields []docautodom.Field, dis docautodom.Disagreement) string {
	label := dis.Label
	if label == "" {
		for _, f := range fields {
			if f.Key == dis.Field {
				label = f.Label
				break
			}
		}
	}
	if label != "" {
		if dis.Field != "" && label != dis.Field {
			return label + " (" + dis.Field + ")"
		}
		return label
	}
	return dis.Field
}
