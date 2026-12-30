package sitedom

// Named lead forms (migration 000152): the list of forms a site collects
// through, which the Sites panel manages and the site kit renders. Every form
// has a slug (the name <LeadForm form="slug"> puts on the page), a field set,
// a submit label and a success text, and one destination: either a lead task
// inside Paca, provisioned as its own api_trigger -> honeypot -> timing ->
// create_task -> notify graph, or a webhook node of one of the project's
// automations, which the form posts to through the platform's public
// automation entry.
//
// The legacy intake on the sites row keeps working: the /leads endpoints are
// wrappers over the form 'main', and the backfill hands an existing intake to
// that form so nothing a site already collects changes underneath it.

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
)

// The field types the kit's component renders. Mirrors the component's own
// branch on field.type, so a type outside this set would render as a text
// input and silently lose its meaning.
const (
	FormFieldText     = "text"
	FormFieldEmail    = "email"
	FormFieldTel      = "tel"
	FormFieldTextarea = "textarea"
	FormFieldSelect   = "select"
	FormFieldCheckbox = "checkbox"
)

// The destinations a form can have.
const (
	// DestinationLeadTask makes the submission a task in Paca, behind the
	// provisioned anti-spam graph.
	DestinationLeadTask = "lead_task"
	// DestinationAutomation posts the submission to a webhook node of one of
	// the project's automations, which decides what happens next.
	DestinationAutomation = "automation"
)

// Caps. A site's forms are a curated set and its fields a short questionnaire,
// so the ceilings are small on purpose: they are what keeps forms.json (and the
// graph provisioned for each lead_task form) from growing without a decision.
const (
	// MaxSiteForms is how many forms one site can carry.
	MaxSiteForms = 10
	// MaxSiteFormFields is how many inputs one form can carry.
	MaxSiteFormFields = 12
	// MaxSiteFormOptions caps one select's option list.
	MaxSiteFormOptions = 20
	// MaxSiteFormTags caps the routing's extra tag list.
	MaxSiteFormTags = 20
	// MaxLeadNotifyEmails caps the lead notification's explicit e-mail list.
	MaxLeadNotifyEmails = 10
	// MaxLeadDueDays caps how far ahead of the arrival a lead task's due date
	// may be set; 0 is "today".
	MaxLeadDueDays = 365
	// MaxLeadNotifyEmailLength is the RFC 5321 ceiling of a mailbox path, the
	// same bound the mail service enforces for a recipient.
	MaxLeadNotifyEmailLength = 254
	// MaxSiteFormNameLength and MaxSiteFormLabelLength are the text ceilings.
	MaxSiteFormNameLength  = 100
	MaxSiteFormSlugLength  = 40
	MaxSiteFormLabelLength = 120
	MaxSiteFormOptionLen   = 120
	MaxSiteFormSubmitLen   = 60
	MaxSiteFormSuccessLen  = 200
)

// siteFormSlugPattern is the slug's shape: the same URL-safe alphabet the site's
// own slug follows, because the slug names a page anchor (#paca-form-<slug>) and
// a forms.json key. Leading or trailing dashes and doubled dashes are refused.
var siteFormSlugPattern = regexp.MustCompile(`^[a-z0-9]+(?:-[a-z0-9]+)*$`)

// siteFormFieldKeyPattern is the payload key's shape: an HTML input name and an
// automation event field ({{event.<key>}}) at once, so it stays a bare
// lowercase identifier.
var siteFormFieldKeyPattern = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)

// Reserved field keys: the kit's component adds both to every submission and
// the anti-spam graph reads them, so a form field carrying either name would
// overwrite the check it is supposed to pass.
const (
	reservedFormHoneypotKey = "honeypot"
	reservedFormTimingKey   = "lead_seconds"
)

// SiteFormField is one input of a named form. The json tags are the column's
// shape and the kit component's own (key/label/type/required/placeholder/
// options), so the row, forms.json and the graph all read one vocabulary.
type SiteFormField struct {
	// Key is the payload key the submission carries (and the input's name).
	Key string `json:"key"`
	// Label is what the field is called on the page.
	Label string `json:"label"`
	// Type is one of the FormField* constants.
	Type string `json:"type"`
	// Required refuses an empty submission.
	Required bool `json:"required,omitempty"`
	// Placeholder is the input's hint (optional).
	Placeholder string `json:"placeholder,omitempty"`
	// Options are a select's choices (meaningful only for FormFieldSelect).
	Options []string `json:"options,omitempty"`
}

// SiteForm is one named lead form of a site (migration 000152).
type SiteForm struct {
	ID     uuid.UUID
	SiteID uuid.UUID
	// Slug names the form on the page and in forms.json; unique per site and
	// never changed after creation, because a page already renders it.
	Slug string
	// Name is the label the panel shows (the component does not render it).
	Name string
	// Fields are the inputs, in the order the form renders them.
	Fields []SiteFormField
	// SubmitLabel and SuccessText override the kit's own labels; empty keeps
	// the component's localized defaults.
	SubmitLabel string
	SuccessText string
	// DestinationKind is one of the Destination* constants.
	DestinationKind string
	// Lead routing (lead_task only): the project the task lands in (nil is the
	// site's own project), the extra tags and the default assignee.
	LeadProjectID  *uuid.UUID
	LeadTags       []string
	LeadAssigneeID *uuid.UUID
	// LeadTaskTypeID is the task type of the created task in the target
	// project; nil keeps the project's default type.
	LeadTaskTypeID *uuid.UUID
	// LeadDueDays is the due date relative to arrival: 0 is today, N is N days
	// after the submission; nil leaves the due date unset.
	LeadDueDays *int
	// LeadNotifyEmails are the explicit e-mail recipients of the lead
	// notification; non-empty adds a mail_send node to the provisioned graph.
	LeadNotifyEmails []string
	// The form's intake pointers, for either kind: the automation owning the
	// webhook node and the node itself, plus the sealed token that authorises a
	// post. Both stay nil until the destination is provisioned.
	AutomationID *uuid.UUID
	NodeID       *uuid.UUID
	SealedToken  *string
	CreatedAt    time.Time
	UpdatedAt    time.Time
}

// SiteFormRead is one form as the panel and the agent read it: the stored row
// plus the intake derived from it. Token is the unsealed webhook credential,
// carried for exactly the paths that already handle one - the site's own panel
// shows and copies it, as GET /leads has always done, and the kit writes it
// into forms.json inside the site's workspace. The agent-facing MCP formatter
// leaves it out.
type SiteFormRead struct {
	Form *SiteForm
	// WebhookPath is the public automation entry the form posts to
	// (/api/v1/webhooks/automations/<nodeId>), empty until a node exists.
	WebhookPath string
	// Token is the plaintext credential, empty when the row carries none or
	// its sealed copy cannot be opened.
	Token string
	// HasToken says whether the intake carries a credential.
	HasToken bool
	// InboxTaskID is the lead_task form's inbox task, best effort: nil when the
	// graph cannot be read back.
	InboxTaskID *uuid.UUID
	// TargetProjectID is where the form's leads land (the routing target for
	// lead_task, the site's own project for automation).
	TargetProjectID uuid.UUID
}

// SiteFormDestinationOption is one automation a form can post to, as the
// destination picker lists it: the automation's identity plus the webhook
// nodes it already has. Nodes are read, never created here - a form's own node
// is made by SetFormDestination when the caller names none.
type SiteFormDestinationOption struct {
	AutomationID uuid.UUID
	Name         string
	// Status is the automation's lifecycle state as a string, so the picker can
	// mark a draft without importing the engine's type.
	Status string
	// WebhookNodes are the automation's api_trigger nodes, in the graph's own
	// order.
	WebhookNodes []SiteFormWebhookNode
}

// SiteFormWebhookNode is one entry point a form can be pointed at.
type SiteFormWebhookNode struct {
	NodeID uuid.UUID
}

// SiteFormInput is the create/update payload: the fields a form owns. The slug
// is immutable after creation, so an update carries it only to check it.
type SiteFormInput struct {
	Slug        string
	Name        string
	Fields      []SiteFormField
	SubmitLabel string
	SuccessText string
}

// SiteFormDestinationInput is the destination payload: which kind the form
// posts to and, for lead_task, where its task lands. AutomationID is set only
// when the caller picked an existing automation; the service chooses (or
// creates) its webhook node.
type SiteFormDestinationInput struct {
	Kind         string
	ProjectID    *uuid.UUID
	Tags         []string
	AssigneeID   *uuid.UUID
	TaskTypeID   *uuid.UUID
	DueDays      *int
	NotifyEmails []string
	AutomationID *uuid.UUID
	// NodeID names an existing webhook node of the chosen automation; nil lets
	// the service create one.
	NodeID *uuid.UUID
}

// SiteFormDestination is the whole destination in one write: the kind, the lead
// routing and the intake pointers. The service fills it after provisioning, so
// a form's row and its automation never disagree.
type SiteFormDestination struct {
	Kind             string
	LeadProjectID    *uuid.UUID
	LeadTags         []string
	LeadAssigneeID   *uuid.UUID
	LeadTaskTypeID   *uuid.UUID
	LeadDueDays      *int
	LeadNotifyEmails []string
	AutomationID     *uuid.UUID
	NodeID           *uuid.UUID
	SealedToken      *string
}

// Validate checks the create payload. The slug is the page's anchor and the
// forms.json key, so it is the strictest part of the form; the field keys are
// validated for the same reason, as HTML input names and automation event
// fields.
func (in SiteFormInput) Validate() error {
	slug := strings.TrimSpace(in.Slug)
	if slug == "" || utf8.RuneCountInString(slug) > MaxSiteFormSlugLength ||
		!siteFormSlugPattern.MatchString(slug) {
		return ErrSiteFormSlugInvalid
	}
	if utf8.RuneCountInString(strings.TrimSpace(in.Name)) > MaxSiteFormNameLength {
		return ErrSiteFormInvalid
	}
	if utf8.RuneCountInString(in.SubmitLabel) > MaxSiteFormSubmitLen {
		return ErrSiteFormInvalid
	}
	if utf8.RuneCountInString(in.SuccessText) > MaxSiteFormSuccessLen {
		return ErrSiteFormInvalid
	}
	if len(in.Fields) == 0 || len(in.Fields) > MaxSiteFormFields {
		return ErrSiteFormFieldInvalid
	}
	seen := map[string]bool{}
	for _, f := range in.Fields {
		if err := f.Validate(); err != nil {
			return err
		}
		if seen[f.Key] {
			return ErrSiteFormFieldInvalid
		}
		seen[f.Key] = true
	}
	return nil
}

// Validate checks one field: a bare lowercase key the component can render and
// the automation can read, a known type, and a select's options.
func (f SiteFormField) Validate() error {
	if !siteFormFieldKeyPattern.MatchString(f.Key) {
		return ErrSiteFormFieldInvalid
	}
	if f.Key == reservedFormHoneypotKey || f.Key == reservedFormTimingKey {
		return ErrSiteFormFieldInvalid
	}
	switch f.Type {
	case FormFieldText, FormFieldEmail, FormFieldTel, FormFieldTextarea, FormFieldSelect, FormFieldCheckbox:
	default:
		return ErrSiteFormFieldInvalid
	}
	label := strings.TrimSpace(f.Label)
	if label == "" || utf8.RuneCountInString(label) > MaxSiteFormLabelLength {
		return ErrSiteFormFieldInvalid
	}
	if utf8.RuneCountInString(f.Placeholder) > MaxSiteFormLabelLength {
		return ErrSiteFormFieldInvalid
	}
	if f.Type == FormFieldSelect {
		if len(f.Options) == 0 || len(f.Options) > MaxSiteFormOptions {
			return ErrSiteFormFieldInvalid
		}
		for _, o := range f.Options {
			if strings.TrimSpace(o) == "" || utf8.RuneCountInString(o) > MaxSiteFormOptionLen {
				return ErrSiteFormFieldInvalid
			}
		}
	} else if len(f.Options) > 0 {
		// Options on a non-select would be dropped by the component, which is
		// a silent surprise rather than a configuration.
		return ErrSiteFormFieldInvalid
	}
	return nil
}

// Validate checks the destination payload.
func (in SiteFormDestinationInput) Validate() error {
	switch in.Kind {
	case DestinationLeadTask, DestinationAutomation:
	default:
		return ErrSiteFormDestinationInvalid
	}
	if in.Kind == DestinationAutomation && in.AutomationID == nil {
		return ErrSiteFormDestinationInvalid
	}
	if len(in.Tags) > MaxSiteFormTags {
		return ErrSiteFormDestinationInvalid
	}
	for _, t := range in.Tags {
		if strings.TrimSpace(t) == "" {
			return ErrSiteFormDestinationInvalid
		}
	}
	return nil
}

// SiteFormRepository defines storage for a site's named forms.
type SiteFormRepository interface {
	// ListSiteForms returns one site's forms in creation order.
	ListSiteForms(ctx context.Context, siteID uuid.UUID) ([]*SiteForm, error)
	// FindSiteFormByID returns one form of a site
	// (ErrSiteFormNotFound when missing or belonging to another site).
	FindSiteFormByID(ctx context.Context, siteID, formID uuid.UUID) (*SiteForm, error)
	// FindSiteFormBySlug returns the form a page names (nil, nil when the site
	// carries none under that slug).
	FindSiteFormBySlug(ctx context.Context, siteID uuid.UUID, slug string) (*SiteForm, error)
	// CountSiteForms returns how many forms the site holds, the cap's check.
	CountSiteForms(ctx context.Context, siteID uuid.UUID) (int64, error)
	// CreateSiteForm inserts one form row.
	CreateSiteForm(ctx context.Context, form *SiteForm) error
	// UpdateSiteForm writes the editable half of the row: name, fields, submit
	// label and success text. The slug and the destination are not touched.
	UpdateSiteForm(ctx context.Context, form *SiteForm) error
	// SetSiteFormDestination persists where the form's submissions go, in one
	// write: the kind, the lead routing and the intake pointers.
	SetSiteFormDestination(ctx context.Context, formID uuid.UUID, dest SiteFormDestination) error
	// DeleteSiteForm removes one form row.
	DeleteSiteForm(ctx context.Context, siteID, formID uuid.UUID) error
}

// Form errors (migration 000152).
var (
	// ErrSiteFormInvalid rejects a name, submit label or success text past its
	// ceiling, or a form the component could not render.
	ErrSiteFormInvalid = errors.New("site form is invalid")
	// ErrSiteFormSlugInvalid guards the slug's shape: a bare lowercase word or
	// a dashed pair of them, because it names a page anchor and a forms.json
	// key.
	ErrSiteFormSlugInvalid = errors.New("site form slug must be 1-40 lowercase letters, digits or single dashes")
	// ErrSiteFormSlugTaken refuses a second form under a slug the site already
	// uses.
	ErrSiteFormSlugTaken = errors.New("the site already has a form with this slug")
	// ErrSiteFormNotFound guards the reads against a form the site does not
	// hold.
	ErrSiteFormNotFound = errors.New("site form not found")
	// ErrSiteFormLimitReached refuses a form past the per-site cap.
	ErrSiteFormLimitReached = errors.New("the site has reached its form limit")
	// ErrSiteFormFieldInvalid rejects a field the component could not render or
	// the automation could not read: an unknown type, a key that is not a bare
	// identifier, a duplicate key, a reserved key, a select without options.
	ErrSiteFormFieldInvalid = errors.New("site form field is invalid")
	// ErrSiteFormDestinationInvalid rejects a destination the service cannot
	// provision: an unknown kind, an automation destination with no automation.
	ErrSiteFormDestinationInvalid = errors.New("site form destination is invalid")
	// ErrSiteFormAutomationForbidden refuses a destination automation that does
	// not belong to the site's project: the form would post into a project the
	// site's owner may not see.
	ErrSiteFormAutomationForbidden = errors.New("the automation does not belong to the site's project")
	// ErrSiteFormNodeInvalid refuses a webhook node that is not an api_trigger
	// of the chosen automation, or one the engine will not activate.
	ErrSiteFormNodeInvalid = errors.New("the chosen node is not a webhook trigger of the automation")
	// ErrSiteFormNoDestination refuses a read that needs an intake the form
	// does not have yet: its runs, or a regenerated token.
	ErrSiteFormNoDestination = errors.New("the form has no destination yet")
	// ErrSiteFormMainProtected keeps the site's primary form alive - the
	// /leads endpoints serve it, so deleting it would take the legacy contract
	// with it. Re-point it instead.
	ErrSiteFormMainProtected = errors.New("the site's main form cannot be deleted")
)
