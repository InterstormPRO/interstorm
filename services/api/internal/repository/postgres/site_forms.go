package postgres

// Named lead forms (migration 000152_site_forms.sql): storage for the list of
// forms a site collects through. One row per form, the field set and the
// routing tags in JSONB, the intake pointers and the sealed webhook token
// beside them, so listing a site's forms never touches the automation engine
// and the kit pass can build forms.json from the rows alone.

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/google/uuid"

	sitedom "github.com/InterstormPRO/interstorm/services/api/internal/domain/site"
)

// siteFormRecord is the sqlx view of site_forms. Every column is listed
// explicitly: destination_kind carries a CHECK, and the nullable pointers stay
// pointers so a form whose destination is not provisioned yet reads as nil
// rather than as a zero uuid.
type siteFormRecord struct {
	ID               string           `db:"id"`
	SiteID           string           `db:"site_id"`
	Slug             string           `db:"slug"`
	Name             string           `db:"name"`
	Fields           json.RawMessage  `db:"fields"`
	SubmitLabel      string           `db:"submit_label"`
	SuccessText      string           `db:"success_text"`
	DestinationKind  string           `db:"destination_kind"`
	LeadProjectID    *string          `db:"lead_project_id"`
	LeadTags         *json.RawMessage `db:"lead_tags"`
	LeadAssigneeID   *string          `db:"lead_assignee_id"`
	LeadTaskTypeID   *string          `db:"lead_task_type_id"`
	LeadDueDays      *int             `db:"lead_due_days"`
	LeadNotifyEmails []string         `db:"lead_notify_emails"`
	AutomationID     *string          `db:"automation_id"`
	NodeID           *string          `db:"node_id"`
	SealedToken      *string          `db:"sealed_token"`
	CreatedAt        time.Time        `db:"created_at"`
	UpdatedAt        time.Time        `db:"updated_at"`
}

const siteFormCols = `id, site_id, slug, name, fields, submit_label, success_text,
	destination_kind, lead_project_id, lead_tags, lead_assignee_id,
	lead_task_type_id, lead_due_days, lead_notify_emails,
	automation_id, node_id, sealed_token, created_at, updated_at`

// ListSiteForms returns one site's forms in creation order — the panel's list
// and the kit pass's source for forms.json.
func (r *SiteRepository) ListSiteForms(ctx context.Context, siteID uuid.UUID) ([]*sitedom.SiteForm, error) {
	var recs []siteFormRecord
	err := r.db.SelectContext(ctx, &recs, `SELECT `+siteFormCols+` FROM site_forms
		WHERE site_id = $1 ORDER BY created_at, id`, siteID.String())
	if err != nil {
		return nil, err
	}
	out := make([]*sitedom.SiteForm, 0, len(recs))
	for i := range recs {
		out = append(out, siteFormFromRecord(recs[i]))
	}
	return out, nil
}

// FindSiteFormByID returns one form of a site; sitedom.ErrSiteFormNotFound
// when missing or belonging to another site — the caller checks the site it
// was asked about, the same way the AI-materials ledger does.
func (r *SiteRepository) FindSiteFormByID(ctx context.Context, siteID, formID uuid.UUID) (*sitedom.SiteForm, error) {
	var rec siteFormRecord
	err := r.db.GetContext(ctx, &rec, `SELECT `+siteFormCols+` FROM site_forms WHERE id = $1 AND site_id = $2`,
		formID.String(), siteID.String())
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, sitedom.ErrSiteFormNotFound
		}
		return nil, err
	}
	return siteFormFromRecord(rec), nil
}

// FindSiteFormBySlug returns the form a page names, or (nil, nil) when the
// site carries none under that slug — the lazy 'main' creation's check.
func (r *SiteRepository) FindSiteFormBySlug(ctx context.Context, siteID uuid.UUID, slug string) (*sitedom.SiteForm, error) {
	var rec siteFormRecord
	err := r.db.GetContext(ctx, &rec, `SELECT `+siteFormCols+` FROM site_forms WHERE site_id = $1 AND slug = $2`,
		siteID.String(), slug)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		return nil, err
	}
	return siteFormFromRecord(rec), nil
}

// CountSiteForms returns how many forms the site holds — the cap's check.
func (r *SiteRepository) CountSiteForms(ctx context.Context, siteID uuid.UUID) (int64, error) {
	var n int64
	err := r.db.GetContext(ctx, &n, `SELECT COUNT(*) FROM site_forms WHERE site_id = $1`, siteID.String())
	if err != nil {
		return 0, err
	}
	return n, nil
}

// CreateSiteForm inserts one form row. The slug's uniqueness is the database's
// (uq_site_forms_site_slug), so a race between two creates answers the same
// error the pre-check would have.
func (r *SiteRepository) CreateSiteForm(ctx context.Context, form *sitedom.SiteForm) error {
	rec := siteFormToRecord(form)
	_, err := r.db.ExecContext(ctx, `
		INSERT INTO site_forms (id, site_id, slug, name, fields, submit_label, success_text,
		  destination_kind, lead_project_id, lead_tags, lead_assignee_id,
		  lead_task_type_id, lead_due_days, lead_notify_emails,
		  automation_id, node_id, sealed_token, created_at, updated_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19)`,
		rec.ID, rec.SiteID, rec.Slug, rec.Name, rec.Fields, rec.SubmitLabel, rec.SuccessText,
		rec.DestinationKind, rec.LeadProjectID, rec.LeadTags, rec.LeadAssigneeID,
		rec.LeadTaskTypeID, rec.LeadDueDays, leadEmailsArg(rec.LeadNotifyEmails),
		rec.AutomationID, rec.NodeID, rec.SealedToken, rec.CreatedAt, rec.UpdatedAt,
	)
	if err != nil {
		if name, ok := uniqueViolationConstraint(err); ok && name == "uq_site_forms_site_slug" {
			return sitedom.ErrSiteFormSlugTaken
		}
		return err
	}
	return nil
}

// UpdateSiteForm writes the editable half of the row: the name, the fields, the
// submit label and the success text. The slug is immutable (a page already
// renders it) and the destination has its own write, so neither is touched
// here.
func (r *SiteRepository) UpdateSiteForm(ctx context.Context, form *sitedom.SiteForm) error {
	rec := siteFormToRecord(form)
	_, err := r.db.ExecContext(ctx, `
		UPDATE site_forms
		SET name = $2, fields = $3, submit_label = $4, success_text = $5, updated_at = NOW()
		WHERE id = $1 AND site_id = $6`,
		rec.ID, rec.Name, rec.Fields, rec.SubmitLabel, rec.SuccessText, rec.SiteID,
	)
	return err
}

// SetSiteFormDestination persists where the form's submissions go in one write,
// so a form's kind, routing and intake pointers never disagree.
func (r *SiteRepository) SetSiteFormDestination(ctx context.Context, formID uuid.UUID, dest sitedom.SiteFormDestination) error {
	_, err := r.db.ExecContext(ctx, `
		UPDATE site_forms
		SET destination_kind = $2, lead_project_id = $3, lead_tags = $4, lead_assignee_id = $5,
		  lead_task_type_id = $6, lead_due_days = $7, lead_notify_emails = $8,
		  automation_id = $9, node_id = $10, sealed_token = $11, updated_at = NOW()
		WHERE id = $1`,
		formID.String(), dest.Kind, uuidPtrString(dest.LeadProjectID), leadTagsJSONPtr(dest.LeadTags),
		uuidPtrString(dest.LeadAssigneeID), uuidPtrString(dest.LeadTaskTypeID), dest.LeadDueDays,
		leadEmailsArg(dest.LeadNotifyEmails),
		uuidPtrString(dest.AutomationID), uuidPtrString(dest.NodeID), dest.SealedToken,
	)
	return err
}

// DeleteSiteForm removes one form row. The intake it provisioned is the
// service's to deactivate; the row going away is what stops the kit from
// rendering it.
func (r *SiteRepository) DeleteSiteForm(ctx context.Context, siteID, formID uuid.UUID) error {
	_, err := r.db.ExecContext(ctx, `DELETE FROM site_forms WHERE id = $1 AND site_id = $2`,
		formID.String(), siteID.String())
	return err
}

// siteFormFieldsJSON marshals the field set into its JSONB column. The column
// is NOT NULL and an empty set is not a state a form can be in (the validator
// refuses one), so an empty slice still travels as [] rather than NULL.
func siteFormFieldsJSON(fields []sitedom.SiteFormField) json.RawMessage {
	if len(fields) == 0 {
		return json.RawMessage("[]")
	}
	raw, err := json.Marshal(fields)
	if err != nil || len(raw) == 0 {
		return json.RawMessage("[]")
	}
	return json.RawMessage(raw)
}

// siteFormFieldsFromJSON reverses siteFormFieldsJSON; a NULL or unparsable
// column reads as no fields, which the validator refuses on the next write
// rather than the repository papering over.
func siteFormFieldsFromJSON(raw json.RawMessage) []sitedom.SiteFormField {
	if len(raw) == 0 {
		return nil
	}
	var fields []sitedom.SiteFormField
	if err := json.Unmarshal(raw, &fields); err != nil {
		return nil
	}
	return fields
}

func siteFormFromRecord(rec siteFormRecord) *sitedom.SiteForm {
	return &sitedom.SiteForm{
		ID:               mustParseUUID(rec.ID),
		SiteID:           mustParseUUID(rec.SiteID),
		Slug:             rec.Slug,
		Name:             rec.Name,
		Fields:           siteFormFieldsFromJSON(rec.Fields),
		SubmitLabel:      rec.SubmitLabel,
		SuccessText:      rec.SuccessText,
		DestinationKind:  rec.DestinationKind,
		LeadProjectID:    parseUUIDPtr(rec.LeadProjectID),
		LeadTags:         leadTagsFromJSON(rec.LeadTags),
		LeadAssigneeID:   parseUUIDPtr(rec.LeadAssigneeID),
		LeadTaskTypeID:   parseUUIDPtr(rec.LeadTaskTypeID),
		LeadDueDays:      rec.LeadDueDays,
		LeadNotifyEmails: leadEmailsOrNil(rec.LeadNotifyEmails),
		AutomationID:     parseUUIDPtr(rec.AutomationID),
		NodeID:           parseUUIDPtr(rec.NodeID),
		SealedToken:      rec.SealedToken,
		CreatedAt:        rec.CreatedAt,
		UpdatedAt:        rec.UpdatedAt,
	}
}

func siteFormToRecord(form *sitedom.SiteForm) siteFormRecord {
	return siteFormRecord{
		ID:               form.ID.String(),
		SiteID:           form.SiteID.String(),
		Slug:             form.Slug,
		Name:             form.Name,
		Fields:           siteFormFieldsJSON(form.Fields),
		SubmitLabel:      form.SubmitLabel,
		SuccessText:      form.SuccessText,
		DestinationKind:  form.DestinationKind,
		LeadProjectID:    uuidPtrString(form.LeadProjectID),
		LeadTags:         leadTagsJSONPtr(form.LeadTags),
		LeadAssigneeID:   uuidPtrString(form.LeadAssigneeID),
		LeadTaskTypeID:   uuidPtrString(form.LeadTaskTypeID),
		LeadDueDays:      form.LeadDueDays,
		LeadNotifyEmails: form.LeadNotifyEmails,
		AutomationID:     uuidPtrString(form.AutomationID),
		NodeID:           uuidPtrString(form.NodeID),
		SealedToken:      form.SealedToken,
		CreatedAt:        form.CreatedAt,
		UpdatedAt:        form.UpdatedAt,
	}
}

// leadEmailsArg turns the notification list into the text[] the driver
// expects: an empty list is SQL NULL, not an empty array, so "no notification"
// has one representation in the table.
func leadEmailsArg(emails []string) []string {
	if len(emails) == 0 {
		return nil
	}
	return emails
}

// leadEmailsOrNil reads the text[] column back: NULL and an empty array both
// mean "no notification list".
func leadEmailsOrNil(emails []string) []string {
	if len(emails) == 0 {
		return nil
	}
	return emails
}
