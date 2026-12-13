package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jmoiron/sqlx"

	docautodom "github.com/InterstormPRO/interstorm/services/api/internal/domain/docauto"
)

// DocautoRepository persists docauto forms, their published versions and the
// documents produced by the parse block. Versions are append-only: publishing
// never rewrites an existing row, so an automation that pinned a version keeps
// the definition it was built against.
type DocautoRepository struct {
	db *sqlx.DB
}

// NewDocautoRepository returns a repository over the 000112 tables.
func NewDocautoRepository(db *sqlx.DB) *DocautoRepository {
	return &DocautoRepository{db: db}
}

const docautoFormColumns = `id, project_id, name, description, output_format, parent_form_id,
	status, template_file_id, source_file_id, json_template, coverage_threshold,
	fields, rules, created_by, created_at, updated_at`

type docautoFormRecord struct {
	ID                string    `db:"id"`
	ProjectID         string    `db:"project_id"`
	Name              string    `db:"name"`
	Description       string    `db:"description"`
	OutputFormat      string    `db:"output_format"`
	ParentFormID      *string   `db:"parent_form_id"`
	Status            string    `db:"status"`
	TemplateFileID    *string   `db:"template_file_id"`
	SourceFileID      *string   `db:"source_file_id"`
	JSONTemplate      []byte    `db:"json_template"`
	CoverageThreshold int       `db:"coverage_threshold"`
	Fields            []byte    `db:"fields"`
	Rules             []byte    `db:"rules"`
	CreatedBy         *string   `db:"created_by"`
	CreatedAt         time.Time `db:"created_at"`
	UpdatedAt         time.Time `db:"updated_at"`
}

func (r *docautoFormRecord) toDomain() (*docautodom.Form, error) {
	id, err := uuid.Parse(r.ID)
	if err != nil {
		return nil, fmt.Errorf("docauto repo: parse form id: %w", err)
	}
	projectID, err := uuid.Parse(r.ProjectID)
	if err != nil {
		return nil, fmt.Errorf("docauto repo: parse project id: %w", err)
	}
	fields, rules, err := decodeDocautoDefinition(r.Fields, r.Rules)
	if err != nil {
		return nil, err
	}
	form := &docautodom.Form{
		ID:                id,
		ProjectID:         projectID,
		Name:              r.Name,
		Description:       r.Description,
		OutputFormat:      docautodom.OutputFormat(r.OutputFormat),
		ParentFormID:      stringPtrToUUIDPtr(r.ParentFormID),
		Status:            docautodom.FormStatus(r.Status),
		TemplateFileID:    stringPtrToUUIDPtr(r.TemplateFileID),
		SourceFileID:      stringPtrToUUIDPtr(r.SourceFileID),
		JSONTemplate:      docautoRawJSON(r.JSONTemplate),
		CoverageThreshold: r.CoverageThreshold,
		Fields:            fields,
		Rules:             rules,
		CreatedBy:         stringPtrToUUIDPtr(r.CreatedBy),
		CreatedAt:         r.CreatedAt,
		UpdatedAt:         r.UpdatedAt,
	}
	// Repeating groups are not a column: they follow from the fields, which is
	// why the read has to rebuild them.
	form.DeriveRepeats()
	return form, nil
}

type docautoVersionRecord struct {
	ID                string    `db:"id"`
	FormID            string    `db:"form_id"`
	Version           int       `db:"version"`
	OutputFormat      string    `db:"output_format"`
	TemplateFileID    *string   `db:"template_file_id"`
	JSONTemplate      []byte    `db:"json_template"`
	CoverageThreshold int       `db:"coverage_threshold"`
	Fields            []byte    `db:"fields"`
	Rules             []byte    `db:"rules"`
	PublishedBy       *string   `db:"published_by"`
	PublishedAt       time.Time `db:"published_at"`
}

func (r *docautoVersionRecord) toDomain() (*docautodom.FormVersion, error) {
	id, err := uuid.Parse(r.ID)
	if err != nil {
		return nil, fmt.Errorf("docauto repo: parse version id: %w", err)
	}
	formID, err := uuid.Parse(r.FormID)
	if err != nil {
		return nil, fmt.Errorf("docauto repo: parse version form id: %w", err)
	}
	fields, rules, err := decodeDocautoDefinition(r.Fields, r.Rules)
	if err != nil {
		return nil, err
	}
	version := &docautodom.FormVersion{
		ID:                id,
		FormID:            formID,
		Version:           r.Version,
		OutputFormat:      docautodom.OutputFormat(r.OutputFormat),
		TemplateFileID:    stringPtrToUUIDPtr(r.TemplateFileID),
		JSONTemplate:      docautoRawJSON(r.JSONTemplate),
		CoverageThreshold: r.CoverageThreshold,
		Fields:            fields,
		Rules:             rules,
		PublishedBy:       stringPtrToUUIDPtr(r.PublishedBy),
		PublishedAt:       r.PublishedAt,
	}
	version.DeriveRepeats()
	return version, nil
}

// docautoRawJSON copies a nullable jsonb column into a raw message. An empty
// template stays nil rather than becoming the JSON literal "null".
func docautoRawJSON(raw []byte) json.RawMessage {
	if len(raw) == 0 {
		return nil
	}
	out := make(json.RawMessage, len(raw))
	copy(out, raw)
	return out
}

// docautoJSONParam passes a raw template to jsonb, or SQL NULL when the form
// has none.
func docautoJSONParam(raw json.RawMessage) any {
	if len(raw) == 0 {
		return nil
	}
	return []byte(raw)
}

const docautoDocumentColumns = `id, project_id, form_version_id, task_id, source_file_id,
	source_text, values, issues, evidence, confidence, disagreements, repeat_rows,
	verified_at, ocr_trace, status, output_file_id, approved_by, approved_at,
	created_at, updated_at`

type docautoDocumentRecord struct {
	ID            string     `db:"id"`
	ProjectID     string     `db:"project_id"`
	FormVersionID string     `db:"form_version_id"`
	TaskID        *string    `db:"task_id"`
	SourceFileID  *string    `db:"source_file_id"`
	SourceText    string     `db:"source_text"`
	Values        []byte     `db:"values"`
	Issues        []byte     `db:"issues"`
	Evidence      []byte     `db:"evidence"`
	Confidence    []byte     `db:"confidence"`
	Disagreements []byte     `db:"disagreements"`
	RepeatRows    []byte     `db:"repeat_rows"`
	VerifiedAt    *time.Time `db:"verified_at"`
	OCRTrace      []byte     `db:"ocr_trace"`
	Status        string     `db:"status"`
	OutputFileID  *string    `db:"output_file_id"`
	ApprovedBy    *string    `db:"approved_by"`
	ApprovedAt    *time.Time `db:"approved_at"`
	CreatedAt     time.Time  `db:"created_at"`
	UpdatedAt     time.Time  `db:"updated_at"`
}

func (r *docautoDocumentRecord) toDomain() (*docautodom.Document, error) {
	id, err := uuid.Parse(r.ID)
	if err != nil {
		return nil, fmt.Errorf("docauto repo: parse document id: %w", err)
	}
	projectID, err := uuid.Parse(r.ProjectID)
	if err != nil {
		return nil, fmt.Errorf("docauto repo: parse document project id: %w", err)
	}
	formVersionID, err := uuid.Parse(r.FormVersionID)
	if err != nil {
		return nil, fmt.Errorf("docauto repo: parse document version id: %w", err)
	}
	values := map[string]string{}
	if len(r.Values) > 0 {
		if err := json.Unmarshal(r.Values, &values); err != nil {
			return nil, fmt.Errorf("docauto repo: decode values: %w", err)
		}
	}
	issues := []docautodom.Issue{}
	if len(r.Issues) > 0 {
		if err := json.Unmarshal(r.Issues, &issues); err != nil {
			return nil, fmt.Errorf("docauto repo: decode issues: %w", err)
		}
	}
	evidence := map[string]string{}
	if len(r.Evidence) > 0 {
		if err := json.Unmarshal(r.Evidence, &evidence); err != nil {
			return nil, fmt.Errorf("docauto repo: decode evidence: %w", err)
		}
	}
	confidence := map[string]float64{}
	if len(r.Confidence) > 0 {
		if err := json.Unmarshal(r.Confidence, &confidence); err != nil {
			return nil, fmt.Errorf("docauto repo: decode confidence: %w", err)
		}
	}
	disagreements := []docautodom.Disagreement{}
	if len(r.Disagreements) > 0 {
		if err := json.Unmarshal(r.Disagreements, &disagreements); err != nil {
			return nil, fmt.Errorf("docauto repo: decode disagreements: %w", err)
		}
	}
	return &docautodom.Document{
		ID:            id,
		ProjectID:     projectID,
		FormVersionID: formVersionID,
		TaskID:        stringPtrToUUIDPtr(r.TaskID),
		SourceFileID:  stringPtrToUUIDPtr(r.SourceFileID),
		SourceText:    r.SourceText,
		Values:        values,
		Issues:        issues,
		Evidence:      evidence,
		Confidence:    confidence,
		Disagreements: disagreements,
		RepeatRows:    decodeDocautoRepeatRows(r.RepeatRows),
		VerifiedAt:    r.VerifiedAt,
		OCRTrace:      docautoRawJSON(r.OCRTrace),
		Status:        docautodom.DocumentStatus(r.Status),
		OutputFileID:  stringPtrToUUIDPtr(r.OutputFileID),
		ApprovedBy:    stringPtrToUUIDPtr(r.ApprovedBy),
		ApprovedAt:    r.ApprovedAt,
		CreatedAt:     r.CreatedAt,
		UpdatedAt:     r.UpdatedAt,
	}, nil
}

// decodeDocautoRepeatRows reads the repeat rows a parse stored: one list of
// records per repeating group.
func decodeDocautoRepeatRows(raw []byte) map[string][]map[string]string {
	rows := map[string][]map[string]string{}
	if len(raw) == 0 {
		return rows
	}
	if err := json.Unmarshal(raw, &rows); err != nil {
		// A row set that cannot be decoded must not fail reading the document:
		// the values are still usable and the reporter will show the miss.
		return map[string][]map[string]string{}
	}
	return rows
}

func decodeDocautoDefinition(rawFields, rawRules []byte) ([]docautodom.Field, []docautodom.Rule, error) {
	fields := []docautodom.Field{}
	if len(rawFields) > 0 {
		if err := json.Unmarshal(rawFields, &fields); err != nil {
			return nil, nil, fmt.Errorf("docauto repo: decode fields: %w", err)
		}
	}
	rules := []docautodom.Rule{}
	if len(rawRules) > 0 {
		if err := json.Unmarshal(rawRules, &rules); err != nil {
			return nil, nil, fmt.Errorf("docauto repo: decode rules: %w", err)
		}
	}
	return fields, rules, nil
}

func encodeDocautoDefinition(form *docautodom.Form) ([]byte, []byte, error) {
	fields := form.Fields
	if fields == nil {
		fields = []docautodom.Field{}
	}
	rules := form.Rules
	if rules == nil {
		rules = []docautodom.Rule{}
	}
	rawFields, err := json.Marshal(fields)
	if err != nil {
		return nil, nil, fmt.Errorf("docauto repo: encode fields: %w", err)
	}
	rawRules, err := json.Marshal(rules)
	if err != nil {
		return nil, nil, fmt.Errorf("docauto repo: encode rules: %w", err)
	}
	return rawFields, rawRules, nil
}

func docautoUUIDOrNil(id *uuid.UUID) *string {
	if id == nil {
		return nil
	}
	s := id.String()
	return &s
}

// ListForms returns the project's forms, newest first.
func (r *DocautoRepository) ListForms(ctx context.Context, projectID uuid.UUID) ([]*docautodom.Form, error) {
	var records []docautoFormRecord
	err := r.db.SelectContext(ctx, &records, `SELECT `+docautoFormColumns+`
		FROM docauto_forms WHERE project_id = $1 ORDER BY created_at DESC, name`, projectID)
	if err != nil {
		return nil, fmt.Errorf("docauto repo: list forms: %w", err)
	}
	forms := make([]*docautodom.Form, 0, len(records))
	for i := range records {
		form, err := records[i].toDomain()
		if err != nil {
			return nil, err
		}
		forms = append(forms, form)
	}
	return forms, nil
}

// GetForm loads one form of the project.
func (r *DocautoRepository) GetForm(ctx context.Context, projectID, formID uuid.UUID) (*docautodom.Form, error) {
	var rec docautoFormRecord
	err := r.db.GetContext(ctx, &rec, `SELECT `+docautoFormColumns+`
		FROM docauto_forms WHERE project_id = $1 AND id = $2`, projectID, formID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, docautodom.ErrFormNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("docauto repo: get form: %w", err)
	}
	return rec.toDomain()
}

// CreateForm inserts a draft form.
func (r *DocautoRepository) CreateForm(ctx context.Context, form *docautodom.Form) error {
	rawFields, rawRules, err := encodeDocautoDefinition(form)
	if err != nil {
		return err
	}
	var rec docautoFormRecord
	err = r.db.GetContext(ctx, &rec, `INSERT INTO docauto_forms
		(project_id, name, description, output_format, parent_form_id, status,
		 template_file_id, source_file_id, json_template, coverage_threshold,
		 fields, rules, created_by)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9::jsonb,$10,$11::jsonb,$12::jsonb,$13)
		RETURNING `+docautoFormColumns,
		form.ProjectID, form.Name, form.Description, string(form.OutputFormat),
		docautoUUIDOrNil(form.ParentFormID), string(form.Status),
		docautoUUIDOrNil(form.TemplateFileID), docautoUUIDOrNil(form.SourceFileID),
		docautoJSONParam(form.JSONTemplate), form.EffectiveCoverageThreshold(),
		rawFields, rawRules, docautoUUIDOrNil(form.CreatedBy))
	if err != nil {
		if isDocautoUniqueViolation(err) {
			return docautodom.ErrFormNameTaken
		}
		return fmt.Errorf("docauto repo: create form: %w", err)
	}
	created, err := rec.toDomain()
	if err != nil {
		return err
	}
	*form = *created
	return nil
}

// UpdateForm rewrites the editable draft columns.
func (r *DocautoRepository) UpdateForm(ctx context.Context, form *docautodom.Form) error {
	rawFields, rawRules, err := encodeDocautoDefinition(form)
	if err != nil {
		return err
	}
	res, err := r.db.ExecContext(ctx, `UPDATE docauto_forms SET
		name = $3, description = $4, parent_form_id = $5, template_file_id = $6,
		source_file_id = $7, json_template = $8::jsonb, coverage_threshold = $9,
		fields = $10::jsonb, rules = $11::jsonb, updated_at = NOW()
		WHERE project_id = $1 AND id = $2`,
		form.ProjectID, form.ID, form.Name, form.Description,
		docautoUUIDOrNil(form.ParentFormID), docautoUUIDOrNil(form.TemplateFileID),
		docautoUUIDOrNil(form.SourceFileID), docautoJSONParam(form.JSONTemplate),
		form.EffectiveCoverageThreshold(), rawFields, rawRules)
	if err != nil {
		if isDocautoUniqueViolation(err) {
			return docautodom.ErrFormNameTaken
		}
		return fmt.Errorf("docauto repo: update form: %w", err)
	}
	if n, err := res.RowsAffected(); err == nil && n == 0 {
		return docautodom.ErrFormNotFound
	}
	form.UpdatedAt = time.Now()
	return nil
}

// PublishForm inserts the next immutable version and flips the form to
// published in one transaction. MAX(version)+1 is computed inside the
// transaction; the UNIQUE(form_id, version) constraint turns a concurrent
// publish into a retryable error rather than a duplicate.
func (r *DocautoRepository) PublishForm(ctx context.Context, form *docautodom.Form, version *docautodom.FormVersion) error {
	rawFields, rawRules, err := encodeDocautoDefinition(form)
	if err != nil {
		return err
	}
	return WithTx(ctx, r.db, func(tx *sqlx.Tx) error {
		var next int
		if err := tx.GetContext(ctx, &next, `SELECT COALESCE(MAX(version), 0) + 1
			FROM docauto_form_versions WHERE form_id = $1`, form.ID); err != nil {
			return fmt.Errorf("docauto repo: next version: %w", err)
		}
		var rec docautoVersionRecord
		err := tx.GetContext(ctx, &rec, `INSERT INTO docauto_form_versions
			(form_id, version, output_format, template_file_id, json_template,
			 coverage_threshold, fields, rules, published_by)
			VALUES ($1,$2,$3,$4,$5::jsonb,$6,$7::jsonb,$8::jsonb,$9)
			RETURNING id, form_id, version, output_format, template_file_id,
				json_template, coverage_threshold, fields, rules, published_by,
				published_at`,
			form.ID, next, string(form.OutputFormat), docautoUUIDOrNil(form.TemplateFileID),
			docautoJSONParam(form.JSONTemplate), form.EffectiveCoverageThreshold(),
			rawFields, rawRules, docautoUUIDOrNil(version.PublishedBy))
		if err != nil {
			if isDocautoUniqueViolation(err) {
				return fmt.Errorf("%w: a concurrent publish won; retry", docautodom.ErrInvalidInput)
			}
			return fmt.Errorf("docauto repo: insert version: %w", err)
		}
		if _, err := tx.ExecContext(ctx, `UPDATE docauto_forms
			SET status = 'published', updated_at = NOW() WHERE id = $1`, form.ID); err != nil {
			return fmt.Errorf("docauto repo: mark published: %w", err)
		}
		saved, err := rec.toDomain()
		if err != nil {
			return err
		}
		*version = *saved
		return nil
	})
}

// docautoVersionColumns is the read list for a published version; the insert
// in PublishForm returns the same order.
const docautoVersionColumns = `id, form_id, version, output_format, template_file_id,
	json_template, coverage_threshold, fields, rules, published_by, published_at`

// GetVersion loads one published version of a form.
func (r *DocautoRepository) GetVersion(ctx context.Context, formID, versionID uuid.UUID) (*docautodom.FormVersion, error) {
	var rec docautoVersionRecord
	err := r.db.GetContext(ctx, &rec, `SELECT `+docautoVersionColumns+`
		FROM docauto_form_versions WHERE form_id = $1 AND id = $2`, formID, versionID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, docautodom.ErrFormNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("docauto repo: get version: %w", err)
	}
	return rec.toDomain()
}

// GetVersionByID loads a version without knowing its form.
func (r *DocautoRepository) GetVersionByID(ctx context.Context, versionID uuid.UUID) (*docautodom.FormVersion, error) {
	var rec docautoVersionRecord
	err := r.db.GetContext(ctx, &rec, `SELECT `+docautoVersionColumns+`
		FROM docauto_form_versions WHERE id = $1`, versionID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, docautodom.ErrFormNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("docauto repo: get version by id: %w", err)
	}
	return rec.toDomain()
}

// LatestVersion returns the newest published version of a form.
func (r *DocautoRepository) LatestVersion(ctx context.Context, formID uuid.UUID) (*docautodom.FormVersion, error) {
	var rec docautoVersionRecord
	err := r.db.GetContext(ctx, &rec, `SELECT `+docautoVersionColumns+`
		FROM docauto_form_versions WHERE form_id = $1
		ORDER BY version DESC LIMIT 1`, formID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, docautodom.ErrNotPublished
	}
	if err != nil {
		return nil, fmt.Errorf("docauto repo: latest version: %w", err)
	}
	return rec.toDomain()
}

// CreateDocument inserts a parsed document.
func (r *DocautoRepository) CreateDocument(ctx context.Context, doc *docautodom.Document) error {
	payload, err := encodeDocumentPayload(doc)
	if err != nil {
		return err
	}
	var rec docautoDocumentRecord
	err = r.db.GetContext(ctx, &rec, `INSERT INTO docauto_documents
		(project_id, form_version_id, task_id, source_file_id, source_text,
		 values, issues, evidence, confidence, disagreements, repeat_rows,
		 verified_at, ocr_trace, status, output_file_id, approved_by, approved_at)
		VALUES ($1,$2,$3,$4,$5,$6::jsonb,$7::jsonb,$8::jsonb,$9::jsonb,$10::jsonb,$11::jsonb,$12,$13::jsonb,$14,$15,$16,$17)
		RETURNING `+docautoDocumentColumns,
		doc.ProjectID, doc.FormVersionID, docautoUUIDOrNil(doc.TaskID),
		docautoUUIDOrNil(doc.SourceFileID), doc.SourceText,
		payload.values, payload.issues, payload.evidence, payload.confidence,
		payload.disagreements, payload.repeatRows, doc.VerifiedAt,
		docautoJSONParam(doc.OCRTrace),
		string(doc.Status), docautoUUIDOrNil(doc.OutputFileID),
		docautoUUIDOrNil(doc.ApprovedBy), doc.ApprovedAt)
	if err != nil {
		return fmt.Errorf("docauto repo: create document: %w", err)
	}
	created, err := rec.toDomain()
	if err != nil {
		return err
	}
	*doc = *created
	return nil
}

// UpdateDocument rewrites values/issues/status/output and the verification
// result of a document.
func (r *DocautoRepository) UpdateDocument(ctx context.Context, doc *docautodom.Document) error {
	payload, err := encodeDocumentPayload(doc)
	if err != nil {
		return err
	}
	res, err := r.db.ExecContext(ctx, `UPDATE docauto_documents SET
		source_text = $3, values = $4::jsonb, issues = $5::jsonb,
		evidence = $6::jsonb, confidence = $7::jsonb,
		disagreements = $8::jsonb, repeat_rows = $9::jsonb, verified_at = $10,
		ocr_trace = $11::jsonb, status = $12, output_file_id = $13,
		approved_by = $14, approved_at = $15, updated_at = NOW()
		WHERE project_id = $1 AND id = $2`,
		doc.ProjectID, doc.ID, doc.SourceText, payload.values, payload.issues,
		payload.evidence, payload.confidence, payload.disagreements,
		payload.repeatRows, doc.VerifiedAt,
		docautoJSONParam(doc.OCRTrace),
		string(doc.Status), docautoUUIDOrNil(doc.OutputFileID),
		docautoUUIDOrNil(doc.ApprovedBy), doc.ApprovedAt)
	if err != nil {
		return fmt.Errorf("docauto repo: update document: %w", err)
	}
	if n, err := res.RowsAffected(); err == nil && n == 0 {
		return docautodom.ErrDocumentNotFound
	}
	doc.UpdatedAt = time.Now()
	return nil
}

// GetDocument loads one document of the project.
func (r *DocautoRepository) GetDocument(ctx context.Context, projectID, documentID uuid.UUID) (*docautodom.Document, error) {
	var rec docautoDocumentRecord
	err := r.db.GetContext(ctx, &rec, `SELECT `+docautoDocumentColumns+`
		FROM docauto_documents WHERE project_id = $1 AND id = $2`, projectID, documentID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, docautodom.ErrDocumentNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("docauto repo: get document: %w", err)
	}
	return rec.toDomain()
}

// LatestDocumentForTask returns the newest document parsed on a task.
func (r *DocautoRepository) LatestDocumentForTask(ctx context.Context, projectID, taskID uuid.UUID) (*docautodom.Document, error) {
	var rec docautoDocumentRecord
	err := r.db.GetContext(ctx, &rec, `SELECT `+docautoDocumentColumns+`
		FROM docauto_documents WHERE project_id = $1 AND task_id = $2
		ORDER BY created_at DESC LIMIT 1`, projectID, taskID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, docautodom.ErrDocumentNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("docauto repo: latest document: %w", err)
	}
	return rec.toDomain()
}

// docautoDocumentPayload is the JSONB half of a document row, encoded once and
// used by both the insert and the update.
type docautoDocumentPayload struct {
	values        []byte
	issues        []byte
	evidence      []byte
	confidence    []byte
	disagreements []byte
	repeatRows    []byte
}

func encodeDocumentPayload(doc *docautodom.Document) (docautoDocumentPayload, error) {
	var out docautoDocumentPayload
	values := doc.Values
	if values == nil {
		values = map[string]string{}
	}
	issues := doc.Issues
	if issues == nil {
		issues = []docautodom.Issue{}
	}
	evidence := doc.Evidence
	if evidence == nil {
		evidence = map[string]string{}
	}
	confidence := doc.Confidence
	if confidence == nil {
		confidence = map[string]float64{}
	}
	disagreements := doc.Disagreements
	if disagreements == nil {
		disagreements = []docautodom.Disagreement{}
	}
	repeatRows := doc.RepeatRows
	if repeatRows == nil {
		repeatRows = map[string][]map[string]string{}
	}
	rawRepeatRows, err := json.Marshal(repeatRows)
	if err != nil {
		return out, fmt.Errorf("docauto repo: encode repeat rows: %w", err)
	}
	rawValues, err := json.Marshal(values)
	if err != nil {
		return out, fmt.Errorf("docauto repo: encode values: %w", err)
	}
	rawIssues, err := json.Marshal(issues)
	if err != nil {
		return out, fmt.Errorf("docauto repo: encode issues: %w", err)
	}
	rawEvidence, err := json.Marshal(evidence)
	if err != nil {
		return out, fmt.Errorf("docauto repo: encode evidence: %w", err)
	}
	rawConfidence, err := json.Marshal(confidence)
	if err != nil {
		return out, fmt.Errorf("docauto repo: encode confidence: %w", err)
	}
	rawDisagreements, err := json.Marshal(disagreements)
	if err != nil {
		return out, fmt.Errorf("docauto repo: encode disagreements: %w", err)
	}
	out.values = rawValues
	out.issues = rawIssues
	out.evidence = rawEvidence
	out.confidence = rawConfidence
	out.disagreements = rawDisagreements
	out.repeatRows = rawRepeatRows
	return out, nil
}

func isDocautoUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505"
}
