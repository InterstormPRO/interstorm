package sitesvc

// Named lead forms (migration 000152): the service half. A form is a row that
// owns its fields, its labels and one destination, and the destination is what
// turns a submission into something - a lead task behind the provisioned
// anti-spam graph, or a post into a webhook node of one of the project's
// automations.
//
// The site's 'main' form is the intake the /leads endpoints have always served.
// The migration's backfill hands an existing intake to it, and a site that
// never had one gets the row on its first read, exactly where LeadIntake used
// to provision. The legacy columns on the sites row are therefore read once
// and then left alone: the form row is the only source of truth.
//
// Every write ends in a kit pass, which rewrites src/paca-kit/forms.json from
// the rows and commits it the way a branding save does. A read never does -
// listing a site's forms must not run a build.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"

	automationdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/automation"
	projectdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/project"
	sitedom "github.com/InterstormPRO/interstorm/services/api/internal/domain/site"
)

// formDestinationListLimit caps how many automations the destination picker
// lists. A site's project holds a handful in practice; the cap keeps the
// per-automation graph read that follows bounded if it does not.
const formDestinationListLimit = 50

// formRunsPageSize is the newest page of a form's runs the journal shows, the
// same default the leads journal has always used.
const formRunsPageSize = 20

// defaultMainFormFields is the form every site starts with: the three inputs
// the Leads panel's copyable snippet has always offered, kept identical so
// installing the kit over an existing form changes nothing about what the
// intake receives.
func defaultMainFormFields() []sitedom.SiteFormField {
	return []sitedom.SiteFormField{
		{Key: "name", Label: "Name", Type: sitedom.FormFieldText, Required: true},
		{Key: "email", Label: "Email", Type: sitedom.FormFieldEmail},
		{Key: "message", Label: "Message", Type: sitedom.FormFieldTextarea},
	}
}

// formDisplayName is what the automation builder calls a form: the label the
// owner gave it, or its slug when they gave none. The slug is what the page
// names, so it is never a mystery in the builder's list.
func formDisplayName(form *sitedom.SiteForm) string {
	if name := strings.TrimSpace(form.Name); name != "" {
		return name
	}
	return form.Slug
}

// formLeadTarget is where a form's leads land: the routing target when the
// form names one, the site's own project otherwise.
func formLeadTarget(site *sitedom.Site, form *sitedom.SiteForm) uuid.UUID {
	if form.LeadProjectID != nil {
		return *form.LeadProjectID
	}
	return site.ProjectID
}

// -------------------------------------------------------------------------
// The site's primary form
// -------------------------------------------------------------------------

// ensureMainForm returns the site's 'main' form, creating its row on first
// read. That is where the legacy intake used to be provisioned, so the row is
// what makes GET /leads keep answering; migration 000152's backfill has
// usually already carried an existing intake onto it, and a site that never
// had one gets an empty destination for its caller to fill in.
//
// Creating the row is not provisioning: the caller decides whether a graph is
// needed, so a build that fails leaves the row behind and the next read tries
// again rather than losing the form's identity.
func (s *Service) ensureMainForm(ctx context.Context, site *sitedom.Site) (*sitedom.SiteForm, error) {
	form, err := s.repo.FindSiteFormBySlug(ctx, site.ID, mainFormSlug)
	if err != nil {
		return nil, err
	}
	if form != nil {
		return form, nil
	}
	form = &sitedom.SiteForm{
		ID:              uuid.New(),
		SiteID:          site.ID,
		Slug:            mainFormSlug,
		Name:            mainFormLabel(site.DefaultLocale),
		Fields:          defaultMainFormFields(),
		DestinationKind: sitedom.DestinationLeadTask,
		// Adopt whatever intake the site row still carries - a site whose
		// graph predates the backfill, so nothing it already collects moves.
		LeadProjectID:  site.LeadProjectID,
		LeadTags:       site.LeadTags,
		LeadAssigneeID: site.LeadAssigneeID,
		AutomationID:   site.LeadAutomationID,
		NodeID:         site.IngestNodeID,
		SealedToken:    site.LeadSealedToken,
	}
	if err := s.repo.CreateSiteForm(ctx, form); err != nil {
		return nil, err
	}
	// An adopted intake is already live, so forms.json has to catch up with
	// it. A fresh unrouted row contributes nothing to the file yet - the kit
	// leaves out a form with no webhook node, and the destination write is
	// what puts one there.
	if form.AutomationID != nil {
		s.syncFormsFile(ctx, site)
	}
	return form, nil
}

// mainForm loads the site's primary form for the /leads wrappers.
func (s *Service) mainForm(ctx context.Context, projectID, siteID uuid.UUID) (*sitedom.Site, *sitedom.SiteForm, error) {
	site, err := s.repo.FindVisibleSiteInProject(ctx, projectID, siteID)
	if err != nil {
		return nil, nil, err
	}
	form, err := s.ensureMainForm(ctx, site)
	if err != nil {
		return nil, nil, err
	}
	return site, form, nil
}

// form loads one of the site's forms, refusing one that belongs to another
// site even when its id is guessable.
func (s *Service) form(ctx context.Context, projectID, siteID, formID uuid.UUID) (*sitedom.Site, *sitedom.SiteForm, error) {
	site, err := s.repo.FindVisibleSiteInProject(ctx, projectID, siteID)
	if err != nil {
		return nil, nil, err
	}
	form, err := s.repo.FindSiteFormByID(ctx, site.ID, formID)
	if err != nil {
		return nil, nil, err
	}
	return site, form, nil
}

// -------------------------------------------------------------------------
// Reads
// -------------------------------------------------------------------------

// ListSiteForms returns the site's forms in creation order, each with the
// intake derived from it. The primary form is created on first call, so a site
// never answers with an empty list.
func (s *Service) ListSiteForms(ctx context.Context, projectID, siteID uuid.UUID) ([]*sitedom.SiteFormRead, error) {
	site, err := s.repo.FindVisibleSiteInProject(ctx, projectID, siteID)
	if err != nil {
		return nil, err
	}
	if _, err := s.ensureMainForm(ctx, site); err != nil {
		return nil, err
	}
	forms, err := s.repo.ListSiteForms(ctx, site.ID)
	if err != nil {
		return nil, err
	}
	out := make([]*sitedom.SiteFormRead, 0, len(forms))
	for _, form := range forms {
		out = append(out, s.formRead(ctx, site, form))
	}
	return out, nil
}

// formRead assembles one form as the panel reads it: the row plus its webhook
// path, its unsealed credential and - for a lead form - the inbox task its
// graph posts under. The inbox link is best effort, exactly as the legacy
// intake's was: a graph the engine cannot read back costs the UI its link and
// never the form itself.
func (s *Service) formRead(ctx context.Context, site *sitedom.Site, form *sitedom.SiteForm) *sitedom.SiteFormRead {
	read := &sitedom.SiteFormRead{Form: form, TargetProjectID: formLeadTarget(site, form)}
	if form.AutomationID == nil || form.NodeID == nil {
		return read
	}
	read.WebhookPath = leadWebhookPathPrefix + form.NodeID.String()
	if form.SealedToken != nil && *form.SealedToken != "" {
		read.HasToken = true
		// A seal the instance cannot open is the same state as no token: the
		// form still posts, the panel just cannot show the credential.
		if plain, err := s.decryptSecret(*form.SealedToken); err == nil {
			read.Token = plain
		}
	}
	if form.DestinationKind == sitedom.DestinationLeadTask {
		read.InboxTaskID = s.inboxTaskIDFor(ctx, read.TargetProjectID, *form.AutomationID)
	}
	return read
}

// ListFormRuns returns the newest page of one form's automation runs - the
// journal the destination picker shows next to the form.
func (s *Service) ListFormRuns(ctx context.Context, projectID, siteID, formID uuid.UUID, limit int) ([]*automationdom.Run, error) {
	site, form, err := s.form(ctx, projectID, siteID, formID)
	if err != nil {
		return nil, err
	}
	if form.AutomationID == nil {
		return nil, sitedom.ErrSiteFormNoDestination
	}
	if s.leadsAutomations == nil {
		return nil, sitedom.ErrLeadIntakeUnavailable
	}
	if limit <= 0 || limit > 100 {
		limit = formRunsPageSize
	}
	runs, _, err := s.leadsAutomations.ListRuns(ctx, formLeadTarget(site, form), *form.AutomationID, nil, limit)
	return runs, err
}

// ListFormDestinations lists the automations a form can post to: the site's
// project's automations, each with the webhook nodes it already has. Nothing
// is created or changed here - the picker reads, SetFormDestination writes.
func (s *Service) ListFormDestinations(ctx context.Context, projectID, siteID uuid.UUID) ([]*sitedom.SiteFormDestinationOption, error) {
	site, err := s.repo.FindVisibleSiteInProject(ctx, projectID, siteID)
	if err != nil {
		return nil, err
	}
	if s.leadsAutomations == nil {
		return nil, sitedom.ErrLeadIntakeUnavailable
	}
	autos, _, err := s.leadsAutomations.ListAutomations(ctx, site.ProjectID, nil, nil, nil, formDestinationListLimit)
	if err != nil {
		return nil, err
	}
	out := make([]*sitedom.SiteFormDestinationOption, 0, len(autos))
	for _, auto := range autos {
		opt := &sitedom.SiteFormDestinationOption{
			AutomationID: auto.ID,
			Name:         auto.Name,
			Status:       string(auto.Status),
		}
		graph, err := s.leadsAutomations.GetAutomation(ctx, site.ProjectID, auto.ID)
		if err != nil || graph == nil {
			// A graph the engine cannot read still belongs to the project; it
			// simply offers no node yet, and SetFormDestination creates one.
			out = append(out, opt)
			continue
		}
		for _, n := range graph.Nodes {
			if n.Kind == automationdom.KindTrigger &&
				automationdom.TriggerType(n.Type) == automationdom.TriggerAPITrigger {
				opt.WebhookNodes = append(opt.WebhookNodes, sitedom.SiteFormWebhookNode{NodeID: n.ID})
			}
		}
		out = append(out, opt)
	}
	return out, nil
}

// -------------------------------------------------------------------------
// Writes
// -------------------------------------------------------------------------

// CreateSiteForm adds a form to the site. The slug is the page's anchor and
// the forms.json key, so it is fixed once written; a new form starts unrouted
// and collects nothing until SetFormDestination gives it somewhere to go.
func (s *Service) CreateSiteForm(ctx context.Context, projectID, siteID uuid.UUID, in sitedom.SiteFormInput) (*sitedom.SiteFormRead, error) {
	site, err := s.repo.FindVisibleSiteInProject(ctx, projectID, siteID)
	if err != nil {
		return nil, err
	}
	in.Slug = strings.TrimSpace(in.Slug)
	in.Name = strings.TrimSpace(in.Name)
	in.SubmitLabel = strings.TrimSpace(in.SubmitLabel)
	in.SuccessText = strings.TrimSpace(in.SuccessText)
	if err := in.Validate(); err != nil {
		return nil, err
	}
	count, err := s.repo.CountSiteForms(ctx, site.ID)
	if err != nil {
		return nil, err
	}
	if count >= int64(sitedom.MaxSiteForms) {
		return nil, sitedom.ErrSiteFormLimitReached
	}
	form := &sitedom.SiteForm{
		ID:              uuid.New(),
		SiteID:          site.ID,
		Slug:            in.Slug,
		Name:            in.Name,
		Fields:          in.Fields,
		SubmitLabel:     in.SubmitLabel,
		SuccessText:     in.SuccessText,
		DestinationKind: sitedom.DestinationLeadTask,
	}
	if err := s.repo.CreateSiteForm(ctx, form); err != nil {
		return nil, err
	}
	s.syncFormsFile(ctx, site)
	return s.formRead(ctx, site, form), nil
}

// UpdateSiteForm rewrites the editable half of a form: its name, fields, submit
// label and success text. The slug and the destination are not touched - a page
// already names the slug, and moving a form's destination is a separate write
// that re-provisions its graph.
func (s *Service) UpdateSiteForm(ctx context.Context, projectID, siteID, formID uuid.UUID, in sitedom.SiteFormInput) (*sitedom.SiteFormRead, error) {
	site, form, err := s.form(ctx, projectID, siteID, formID)
	if err != nil {
		return nil, err
	}
	// The slug is immutable; a payload that carries a different one is refused
	// rather than silently ignored, because the caller believes it renamed.
	if slug := strings.TrimSpace(in.Slug); slug != "" && slug != form.Slug {
		return nil, sitedom.ErrSiteFormSlugInvalid
	}
	in.Slug = form.Slug
	in.Name = strings.TrimSpace(in.Name)
	in.SubmitLabel = strings.TrimSpace(in.SubmitLabel)
	in.SuccessText = strings.TrimSpace(in.SuccessText)
	if err := in.Validate(); err != nil {
		return nil, err
	}
	form.Name = in.Name
	form.Fields = in.Fields
	form.SubmitLabel = in.SubmitLabel
	form.SuccessText = in.SuccessText
	if err := s.repo.UpdateSiteForm(ctx, form); err != nil {
		return nil, err
	}
	s.syncFormsFile(ctx, site)
	return s.formRead(ctx, site, form), nil
}

// DeleteSiteForm removes a form and deactivates the graph it provisioned. The
// site's primary form is refused: the /leads endpoints serve it, so deleting it
// would take the legacy contract with it.
func (s *Service) DeleteSiteForm(ctx context.Context, projectID, siteID, formID uuid.UUID) error {
	site, form, err := s.form(ctx, projectID, siteID, formID)
	if err != nil {
		return err
	}
	if form.Slug == mainFormSlug {
		return sitedom.ErrSiteFormMainProtected
	}
	// A lead form owns its automation, so it is the one thing here the service
	// can put out of action. Best effort, and after the row is gone the graph
	// would only be a draft in the builder's list either way.
	if form.DestinationKind == sitedom.DestinationLeadTask && form.AutomationID != nil && s.leadsAutomations != nil {
		_, _ = s.leadsAutomations.Deactivate(ctx, formLeadTarget(site, form), *form.AutomationID)
	}
	if err := s.repo.DeleteSiteForm(ctx, site.ID, form.ID); err != nil {
		return err
	}
	s.syncFormsFile(ctx, site)
	return nil
}

// SetFormDestination decides where a form's submissions go and answers with the
// form and the fresh plaintext token - empty when the write kept the credential
// it already had.
func (s *Service) SetFormDestination(ctx context.Context, projectID, siteID, actorID, formID uuid.UUID, in sitedom.SiteFormDestinationInput) (*sitedom.SiteFormRead, string, error) {
	site, form, err := s.form(ctx, projectID, siteID, formID)
	if err != nil {
		return nil, "", err
	}
	read, res, err := s.setFormDestination(ctx, site, form, actorID, in)
	if err != nil {
		return nil, "", err
	}
	return read, res.Token, nil
}

// RegenerateFormToken revokes the form's current webhook token and mints a new
// one, returning its plaintext - the only time it is available. A form with no
// destination yet is provisioned first, so the call always ends with a
// credential the form can post under.
func (s *Service) RegenerateFormToken(ctx context.Context, projectID, siteID, formID uuid.UUID) (string, error) {
	site, form, err := s.form(ctx, projectID, siteID, formID)
	if err != nil {
		return "", err
	}
	return s.mintFormToken(ctx, site, form)
}

// mintFormToken is RegenerateFormToken's half that already holds the site and
// the row, shared with the /leads wrapper.
func (s *Service) mintFormToken(ctx context.Context, site *sitedom.Site, form *sitedom.SiteForm) (string, error) {
	if form.AutomationID == nil || form.NodeID == nil {
		if s.leadsAutomations == nil || s.leadsTasks == nil {
			return "", sitedom.ErrLeadIntakeUnavailable
		}
		res, err := s.provisionFormGraph(ctx, site, form, leadRoutingForForm(site, form), form.LeadProjectID)
		if err != nil {
			return "", err
		}
		s.syncFormsFile(ctx, site)
		return res.Token, nil
	}
	target := formLeadTarget(site, form)
	raw, sealed, err := s.mintWebhookToken(ctx, target, *form.AutomationID, *form.NodeID, site.CreatedBy)
	if err != nil {
		return "", err
	}
	if err := s.repo.SetSiteFormDestination(ctx, form.ID, sitedom.SiteFormDestination{
		Kind:             form.DestinationKind,
		LeadProjectID:    form.LeadProjectID,
		LeadTags:         form.LeadTags,
		LeadAssigneeID:   form.LeadAssigneeID,
		LeadTaskTypeID:   form.LeadTaskTypeID,
		LeadDueDays:      form.LeadDueDays,
		LeadNotifyEmails: form.LeadNotifyEmails,
		AutomationID:     form.AutomationID,
		NodeID:           form.NodeID,
		SealedToken:      &sealed,
	}); err != nil {
		return "", err
	}
	form.SealedToken = &sealed
	s.syncFormsFile(ctx, site)
	return raw, nil
}

// setFormDestination is the shared body of SetFormDestination: the two kinds
// are provisioned differently, but both end in one row write and one kit pass.
func (s *Service) setFormDestination(ctx context.Context, site *sitedom.Site, form *sitedom.SiteForm, actorID uuid.UUID, in sitedom.SiteFormDestinationInput) (*sitedom.SiteFormRead, *leadGraphResult, error) {
	if err := in.Validate(); err != nil {
		return nil, nil, err
	}
	switch in.Kind {
	case sitedom.DestinationLeadTask:
		return s.setLeadTaskDestination(ctx, site, form, actorID, in)
	case sitedom.DestinationAutomation:
		return s.setAutomationDestination(ctx, site, form, in)
	default:
		return nil, nil, sitedom.ErrSiteFormDestinationInvalid
	}
}

// setLeadTaskDestination re-provisions the form's graph inside its routing
// target and deactivates the one it replaces. The routing is baked into the
// graph (tags and assignee are create_task fields, the receiver project owns
// the whole automation), so every change rebuilds it: the new graph goes live
// first and the old intake is put out of action afterwards, which means a
// failed deactivation can never leave a dead form.
func (s *Service) setLeadTaskDestination(ctx context.Context, site *sitedom.Site, form *sitedom.SiteForm, actorID uuid.UUID, in sitedom.SiteFormDestinationInput) (*sitedom.SiteFormRead, *leadGraphResult, error) {
	if s.leadsAutomations == nil || s.leadsTasks == nil {
		return nil, nil, sitedom.ErrLeadIntakeUnavailable
	}
	target := site.ProjectID
	if in.ProjectID != nil {
		target = *in.ProjectID
	}
	// Cross-project routing: the caller must be a member of the receiver -
	// leads from this form would otherwise land in a project they cannot see.
	if target != site.ProjectID {
		if s.leadsMembers == nil {
			return nil, nil, sitedom.ErrLeadIntakeUnavailable
		}
		if _, err := s.leadsMembers.FindMember(ctx, target, actorID); err != nil {
			if errors.Is(err, projectdom.ErrMemberNotFound) {
				return nil, nil, sitedom.ErrLeadRoutingTargetForbidden
			}
			return nil, nil, err
		}
		// The allow-list is the second, independent half: a member of the receiver
		// may file a task there by hand, which says nothing about this site being
		// allowed to file them on its own. Only a super admin's grant says that, and
		// an unwired gate refuses rather than asking nobody.
		if s.leadsCross == nil {
			return nil, nil, sitedom.ErrLeadRoutingTargetNotAllowed
		}
		if err := s.leadsCross.EnsureCrossProject(ctx, site.ProjectID, target, projectdom.CrossOpTasks); err != nil {
			if errors.Is(err, projectdom.ErrCrossProjectNotAllowed) {
				return nil, nil, sitedom.ErrLeadRoutingTargetNotAllowed
			}
			return nil, nil, err
		}
	}
	// The assignee must exist in the receiver too, or the lead task could never
	// be assigned there.
	if in.AssigneeID != nil {
		if s.leadsMembers == nil {
			return nil, nil, sitedom.ErrLeadIntakeUnavailable
		}
		if _, err := s.leadsMembers.FindMember(ctx, target, *in.AssigneeID); err != nil {
			if errors.Is(err, projectdom.ErrMemberNotFound) {
				return nil, nil, sitedom.ErrLeadAssigneeInvalid
			}
			return nil, nil, err
		}
	}
	// The task type must belong to the receiver: a type id from anywhere else
	// would let the create_task node carry a type the project cannot render.
	if in.TaskTypeID != nil {
		if s.leadTaskTypes == nil {
			return nil, nil, sitedom.ErrLeadIntakeUnavailable
		}
		types, err := s.leadTaskTypes.ListTaskTypes(ctx, target)
		if err != nil {
			return nil, nil, err
		}
		found := false
		for _, t := range types {
			if t != nil && t.ID == *in.TaskTypeID {
				found = true
				break
			}
		}
		if !found {
			return nil, nil, sitedom.ErrLeadTaskTypeInvalid
		}
	}
	if in.DueDays != nil && (*in.DueDays < 0 || *in.DueDays > sitedom.MaxLeadDueDays) {
		return nil, nil, sitedom.ErrLeadDueDaysInvalid
	}
	// Notification e-mails are validated here rather than by the automation
	// engine: a bad address would otherwise only surface as a failed run, long
	// after the save the owner thought was accepted.
	emails, err := normalizeLeadNotifyEmails(in.NotifyEmails)
	if err != nil {
		return nil, nil, err
	}
	// A notification writes through a mailbox of the receiver project (the
	// worker refuses any other), so a receiver with none is refused at save
	// time instead of silently sending nothing.
	var mailboxID *uuid.UUID
	if len(emails) > 0 {
		mailboxID, err = s.resolveLeadMailbox(ctx, target)
		if err != nil {
			return nil, nil, err
		}
		if mailboxID == nil {
			return nil, nil, sitedom.ErrLeadNotifyMailboxMissing
		}
	}
	// Normalize: routing back into the site's own project stores nil - the
	// default routing - rather than a redundant copy of the project id.
	var storedProject *uuid.UUID
	if in.ProjectID != nil && *in.ProjectID != site.ProjectID {
		storedProject = in.ProjectID
	}

	oldProject, oldAutomation := formLeadTarget(site, form), form.AutomationID
	routing := leadRouting{
		Target:       target,
		Tags:         in.Tags,
		Assignee:     in.AssigneeID,
		Label:        formDisplayName(form),
		TaskTypeID:   in.TaskTypeID,
		DueDays:      in.DueDays,
		NotifyEmails: emails,
		MailboxID:    mailboxID,
	}
	res, err := s.provisionFormGraph(ctx, site, form, routing, storedProject)
	if err != nil {
		return nil, nil, err
	}
	if oldAutomation != nil {
		_, _ = s.leadsAutomations.Deactivate(ctx, oldProject, *oldAutomation)
	}
	s.syncFormsFile(ctx, site)
	return s.formRead(ctx, site, form), res, nil
}

// setAutomationDestination points a form at a webhook node of one of the
// project's automations. The node is either the one the caller named - which
// has to be an api_trigger of that automation - or a fresh one the service
// creates, because an automation a form can post into does not have to have a
// webhook node yet.
func (s *Service) setAutomationDestination(ctx context.Context, site *sitedom.Site, form *sitedom.SiteForm, in sitedom.SiteFormDestinationInput) (*sitedom.SiteFormRead, *leadGraphResult, error) {
	if s.leadsAutomations == nil {
		return nil, nil, sitedom.ErrLeadIntakeUnavailable
	}
	// The engine scopes a graph read by project, so anything it answers with
	// other than this project's automation is one the site's owner may not see.
	graph, err := s.leadsAutomations.GetAutomation(ctx, site.ProjectID, *in.AutomationID)
	if err != nil || graph == nil || graph.Automation == nil {
		return nil, nil, sitedom.ErrSiteFormAutomationForbidden
	}
	nodeID, err := s.formWebhookNodeID(ctx, site, graph, in.NodeID)
	if err != nil {
		return nil, nil, err
	}
	// A draft automation's webhook would never fire: activating it is what puts
	// the node's entry point live. An automation that is already active keeps
	// its state - re-activating would only re-validate a graph the engine has
	// already accepted.
	if graph.Automation.Status != automationdom.StatusActive {
		if _, err := s.leadsAutomations.Activate(ctx, site.ProjectID, graph.Automation.ID); err != nil {
			return nil, nil, fmt.Errorf("%w: %s", sitedom.ErrSiteFormDestinationInvalid, err.Error())
		}
	}
	// Re-pointing a form at the node it already posts to keeps the credential
	// it has: minting would revoke a token something else may be using. An
	// automation destination owns no inbox task, so the result carries none.
	if form.AutomationID != nil && form.NodeID != nil &&
		*form.AutomationID == graph.Automation.ID && *form.NodeID == nodeID &&
		form.SealedToken != nil && *form.SealedToken != "" {
		return s.formRead(ctx, site, form), &leadGraphResult{
			AutomationID: graph.Automation.ID,
			NodeID:       nodeID,
			Target:       site.ProjectID,
		}, nil
	}
	raw, sealed, err := s.mintWebhookToken(ctx, site.ProjectID, graph.Automation.ID, nodeID, site.CreatedBy)
	if err != nil {
		return nil, nil, err
	}
	if err := s.repo.SetSiteFormDestination(ctx, form.ID, sitedom.SiteFormDestination{
		Kind:         sitedom.DestinationAutomation,
		AutomationID: &graph.Automation.ID,
		NodeID:       &nodeID,
		SealedToken:  &sealed,
	}); err != nil {
		return nil, nil, err
	}
	form.DestinationKind = sitedom.DestinationAutomation
	form.LeadProjectID = nil
	form.LeadTags = nil
	form.LeadAssigneeID = nil
	form.LeadTaskTypeID = nil
	form.LeadDueDays = nil
	form.LeadNotifyEmails = nil
	form.AutomationID = &graph.Automation.ID
	form.NodeID = &nodeID
	form.SealedToken = &sealed
	s.syncFormsFile(ctx, site)
	return s.formRead(ctx, site, form), &leadGraphResult{
		AutomationID: graph.Automation.ID,
		NodeID:       nodeID,
		Target:       site.ProjectID,
		Token:        raw,
	}, nil
}

// formWebhookNodeID picks the node a form posts to: the one the caller named,
// which must be an api_trigger of the automation, or a fresh one. A taskless
// trigger is legitimate here - the form decides what happens next, and
// validateTaskReachability only objects when such a trigger reaches a node
// that needs a task, which a lone webhook node never does.
func (s *Service) formWebhookNodeID(ctx context.Context, site *sitedom.Site, graph *automationdom.Graph, named *uuid.UUID) (uuid.UUID, error) {
	if named != nil {
		for _, n := range graph.Nodes {
			if n.ID == *named && n.Kind == automationdom.KindTrigger &&
				automationdom.TriggerType(n.Type) == automationdom.TriggerAPITrigger {
				return n.ID, nil
			}
		}
		return uuid.Nil, sitedom.ErrSiteFormNodeInvalid
	}
	// An empty config, not none: the worker unmarshals the trigger's config, and
	// a NULL there would fail every submission.
	cfg, err := json.Marshal(automationdom.TriggerConfig{})
	if err != nil {
		return uuid.Nil, err
	}
	node, err := s.leadsAutomations.AddNode(ctx, site.ProjectID, graph.Automation.ID, automationdom.AddNodeInput{
		Kind:   automationdom.KindTrigger,
		Type:   string(automationdom.TriggerAPITrigger),
		Config: cfg,
		// No InputFields declared, exactly as the lead graph's trigger: the form
		// is built against its own schema, so the node accepts any JSON object
		// and publishes whatever it carries as {{event.*}}.
	})
	if err != nil {
		return uuid.Nil, err
	}
	return node.ID, nil
}

// provisionFormGraph builds the graph one lead form posts into and records its
// pointers, its routing and its sealed token in one row write. storedProject is
// the routing target as the row keeps it: nil for the site's own project.
func (s *Service) provisionFormGraph(ctx context.Context, site *sitedom.Site, form *sitedom.SiteForm, r leadRouting, storedProject *uuid.UUID) (*leadGraphResult, error) {
	var sealed string
	res, err := s.provisionGraph(ctx, site, r, func(ctx context.Context, automationID, nodeID uuid.UUID, token string) error {
		sealed = token
		return s.repo.SetSiteFormDestination(ctx, form.ID, sitedom.SiteFormDestination{
			Kind:             sitedom.DestinationLeadTask,
			LeadProjectID:    storedProject,
			LeadTags:         r.Tags,
			LeadAssigneeID:   r.Assignee,
			LeadTaskTypeID:   r.TaskTypeID,
			LeadDueDays:      r.DueDays,
			LeadNotifyEmails: r.NotifyEmails,
			AutomationID:     &automationID,
			NodeID:           &nodeID,
			SealedToken:      &sealed,
		})
	})
	if err != nil {
		return nil, err
	}
	form.DestinationKind = sitedom.DestinationLeadTask
	form.LeadProjectID = storedProject
	form.LeadTags = r.Tags
	form.LeadAssigneeID = r.Assignee
	form.LeadTaskTypeID = r.TaskTypeID
	form.LeadDueDays = r.DueDays
	form.LeadNotifyEmails = r.NotifyEmails
	form.AutomationID = &res.AutomationID
	form.NodeID = &res.NodeID
	form.SealedToken = &sealed
	return res, nil
}

// -------------------------------------------------------------------------
// The workspace file
// -------------------------------------------------------------------------

// syncFormsFile pushes the site's forms into its workspace: the kit pass
// rewrites src/paca-kit/forms.json from the rows and the auto-commit carries it
// to the linked repository, the same path a branding save takes. An empty diff
// skips the commit, so a write that changed nothing costs no history.
//
// Best effort by design. The row is the source of truth and is already saved
// when this runs; a site without a workspace, one that is not ready, or an
// environment that will not come up simply gets the file on its next kit apply
// rather than failing a form edit over it.
func (s *Service) syncFormsFile(ctx context.Context, site *sitedom.Site) {
	if site == nil || site.Status != sitedom.StatusReady || s.contentEnv == nil || site.EnvironmentID == nil {
		return
	}
	env, err := waitEnvironmentRunning(ctx, s.contentEnv, site, contentEnvWaitTimeout, contentEnvPollInterval)
	if err != nil {
		return
	}
	if _, err := s.applySiteKit(ctx, site, env, siteProjectDirRoot+"/"+site.Slug); err != nil {
		return
	}
}
