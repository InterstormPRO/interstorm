// Package presenter maps domain/infrastructure errors to HTTP responses and
// wraps all payloads in a consistent envelope.
package presenter

import (
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/InterstormPRO/interstorm/services/api/internal/apierr"
	accountdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/account"
	activitydom "github.com/InterstormPRO/interstorm/services/api/internal/domain/activity"
	agentdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/agent"
	annotationdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/annotation"
	apikeydom "github.com/InterstormPRO/interstorm/services/api/internal/domain/apikey"
	attachmentdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/attachment"
	domainauth "github.com/InterstormPRO/interstorm/services/api/internal/domain/auth"
	automationdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/automation"
	docdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/doc"
	docautodom "github.com/InterstormPRO/interstorm/services/api/internal/domain/docauto"
	drivedom "github.com/InterstormPRO/interstorm/services/api/internal/domain/drive"
	embeddingdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/embedding"
	environmentdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/environment"
	feedbackdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/feedback"
	gitdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/git"
	httpsecretdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/httpsecret"
	imagegendom "github.com/InterstormPRO/interstorm/services/api/internal/domain/imagegen"
	knowledgedom "github.com/InterstormPRO/interstorm/services/api/internal/domain/knowledge"
	llmcatalogdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/llmcatalog"
	maildom "github.com/InterstormPRO/interstorm/services/api/internal/domain/mail"
	meetingdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/meeting"
	mfadom "github.com/InterstormPRO/interstorm/services/api/internal/domain/mfa"
	notificationdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/notification"
	onecdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/onec"
	pluginom "github.com/InterstormPRO/interstorm/services/api/internal/domain/plugin"
	projectdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/project"
	roledom "github.com/InterstormPRO/interstorm/services/api/internal/domain/role"
	settingsdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/settings"
	sitedom "github.com/InterstormPRO/interstorm/services/api/internal/domain/site"
	skillpkgdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/skillpkg"
	sprintdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/sprint"
	sqlconndom "github.com/InterstormPRO/interstorm/services/api/internal/domain/sqlconn"
	ssodom "github.com/InterstormPRO/interstorm/services/api/internal/domain/sso"
	taskdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/task"
	userdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/user"
	websearchdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/websearch"
	"github.com/InterstormPRO/interstorm/services/api/internal/transport/http/httpx"
)

// envelope is the standard JSON wrapper for every response.
type envelope struct {
	Success   bool   `json:"success"`
	Data      any    `json:"data,omitempty"`
	ErrorCode string `json:"error_code,omitempty"`
	Error     string `json:"error,omitempty"`
	// ErrorDetails carries structured, non-localized values for the handful
	// of error codes that need them (see apierr.Error.Details) — a client
	// renders its own translated message by interpolating these values
	// rather than displaying Error, which is English-only prose.
	ErrorDetails map[string]string `json:"error_details,omitempty"`
	// Issues lists the located problems of a body that failed validation
	// (see apierr.Error.Issues), e.g. the problems of a role policy.
	Issues    []apierr.Issue `json:"issues,omitempty"`
	RequestID string         `json:"request_id,omitempty"`
}

// OK writes a 200 success response.
func OK(w http.ResponseWriter, r *http.Request, data any) {
	httpx.WriteJSON(w, http.StatusOK, envelope{
		Success:   true,
		Data:      data,
		RequestID: httpx.RequestIDFromContext(r.Context()),
	})
}

// Created writes a 201 success response.
func Created(w http.ResponseWriter, r *http.Request, data any) {
	httpx.WriteJSON(w, http.StatusCreated, envelope{
		Success:   true,
		Data:      data,
		RequestID: httpx.RequestIDFromContext(r.Context()),
	})
}

// NoContent writes a 204 No Content response with no body.
func NoContent(w http.ResponseWriter) {
	w.WriteHeader(http.StatusNoContent)
}

// Accepted writes a 202 Accepted response — used by endpoints that queue
// work for asynchronous processing rather than completing it inline before
// responding (e.g. the automation webhook receiver).
func Accepted(w http.ResponseWriter, r *http.Request, data any) {
	httpx.WriteJSON(w, http.StatusAccepted, envelope{
		Success:   true,
		Data:      data,
		RequestID: httpx.RequestIDFromContext(r.Context()),
	})
}

// Error maps a domain/service error to an HTTP status + error code and writes
// a JSON error envelope.  If err is an *apierr.Error, its code is used
// directly; otherwise the code is derived from known domain sentinel errors.
func Error(w http.ResponseWriter, r *http.Request, err error) {
	// Resolve *apierr.Error once: it both settles the status/code (mirroring
	// statusAndCodeFor's own precedence) and carries any structured Details,
	// so a second errors.As walk isn't needed below.
	var apiErr *apierr.Error
	var status int
	var code apierr.Code
	if errors.As(err, &apiErr) {
		code = apiErr.Code
		status = httpStatusForCode(code)
	} else {
		status, code = statusAndCodeFor(err)
	}

	// For internal/unexpected errors, avoid leaking implementation details to clients.
	publicMsg := err.Error()
	if status == http.StatusInternalServerError || code == apierr.CodeInternalError {
		slog.Error("unhandled error", "error", err, "request_id", httpx.RequestIDFromContext(r.Context()))
		publicMsg = "internal server error"
	}

	var details map[string]string
	var issues []apierr.Issue
	var locked *mfadom.LockedError
	if errors.As(err, &locked) {
		secs := int(locked.RetryAfter.Seconds()) + 1
		details = map[string]string{"retry_after_seconds": strconv.Itoa(secs)}
		w.Header().Set("Retry-After", strconv.Itoa(secs))
	}
	if apiErr != nil {
		details = apiErr.Details
		issues = apiErr.Issues
	}
	// A doc If-Match conflict names the version that is stored now.
	var docConflict *docdom.VersionConflictError
	// A conflict with no stored version (If-Match on a path that has no
	// document) has nothing to name, so it carries no details.
	if details == nil && errors.As(err, &docConflict) && (docConflict.CurrentHash != "" || !docConflict.UpdatedAt.IsZero()) {
		details = map[string]string{
			"content_hash": docConflict.CurrentHash,
			"updated_at":   docConflict.UpdatedAt.UTC().Format(time.RFC3339Nano),
		}
		if docConflict.UpdatedBy != nil {
			details["updated_by"] = docConflict.UpdatedBy.String()
		}
		for k, v := range map[string]string{"note": docConflict.Note, "client": docConflict.Client, "task": docConflict.Task} {
			if v != "" {
				details[k] = v
			}
		}
	}
	var fieldErr *agentdom.FieldNotSupportedError
	if details == nil && errors.As(err, &fieldErr) {
		details = map[string]string{"fields": strings.Join(fieldErr.Fields, ",")}
	}

	// A provider's explanation of a git failure (see gitdom.DetailedError).
	var detailed *gitdom.DetailedError
	if details == nil && errors.As(err, &detailed) && detailed.Detail != "" {
		details = map[string]string{"provider_message": detailed.Detail}
	}

	httpx.WriteJSON(w, status, envelope{
		Success:      false,
		ErrorCode:    string(code),
		Error:        publicMsg,
		ErrorDetails: details,
		Issues:       issues,
		RequestID:    httpx.RequestIDFromContext(r.Context()),
	})
}

// statusAndCodeFor returns the HTTP status and apierr.Code for err.
func statusAndCodeFor(err error) (int, apierr.Code) {
	// Prefer an explicit apierr.Error if one was constructed upstream.
	var apiErr *apierr.Error
	if errors.As(err, &apiErr) {
		return httpStatusForCode(apiErr.Code), apiErr.Code
	}

	// Map domain sentinel errors to codes.
	switch {
	case errors.Is(err, domainauth.ErrInvalidCredentials):
		return http.StatusUnauthorized, apierr.CodeInvalidCredentials
	case errors.Is(err, mfadom.ErrRequired):
		return http.StatusUnauthorized, apierr.CodeMFARequired
	case errors.Is(err, mfadom.ErrInvalidCode):
		return http.StatusUnauthorized, apierr.CodeMFAInvalidCode
	case errors.Is(err, mfadom.ErrLocked):
		return http.StatusTooManyRequests, apierr.CodeTooManyRequests
	case errors.Is(err, mfadom.ErrSelfLockout):
		return http.StatusBadRequest, apierr.CodeSelfLockout
	case errors.Is(err, mfadom.ErrSetupRequired):
		return http.StatusForbidden, apierr.CodeMFASetupRequired
	case errors.Is(err, mfadom.ErrSetupNotRequired):
		return http.StatusForbidden, apierr.CodeForbidden
	case errors.Is(err, mfadom.ErrIPNotAllowed):
		return http.StatusForbidden, apierr.CodeIPNotAllowed
	case errors.Is(err, mfadom.ErrPasswordLoginDisabled):
		return http.StatusForbidden, apierr.CodePasswordLoginDisabled
	case errors.Is(err, mfadom.ErrSSOOnlyNoProvider):
		return http.StatusBadRequest, apierr.CodeSSOOnlyNoProvider
	case errors.Is(err, mfadom.ErrAlreadyEnabled):
		return http.StatusConflict, apierr.CodeMFAAlreadyEnabled
	case errors.Is(err, mfadom.ErrNotEnabled):
		return http.StatusConflict, apierr.CodeMFANotEnabled
	case errors.Is(err, mfadom.ErrUnavailable):
		return http.StatusServiceUnavailable, apierr.CodeMFAUnavailable
	case errors.Is(err, mfadom.ErrPasskeyUnavailable):
		return http.StatusServiceUnavailable, apierr.CodeMFAUnavailable
	case errors.Is(err, mfadom.ErrPasskeyInvalid):
		return http.StatusBadRequest, apierr.CodePasskeyInvalid
	case errors.Is(err, mfadom.ErrPasskeyLimit):
		return http.StatusConflict, apierr.CodePasskeyLimit
	case errors.Is(err, mfadom.ErrPasskeyNotFound):
		return http.StatusNotFound, apierr.CodePasskeyNotFound
	case errors.Is(err, mfadom.ErrInvalidCIDR):
		return http.StatusBadRequest, apierr.CodeInvalidCIDR
	case errors.Is(err, domainauth.ErrTokenInvalid):
		return http.StatusUnauthorized, apierr.CodeTokenInvalid
	case errors.Is(err, domainauth.ErrSessionInvalidated):
		return http.StatusUnauthorized, apierr.CodeTokenInvalid
	case errors.Is(err, userdom.ErrNotFound):
		return http.StatusNotFound, apierr.CodeUserNotFound
	case errors.Is(err, userdom.ErrUsernameTaken):
		return http.StatusConflict, apierr.CodeUsernameTaken
	case errors.Is(err, userdom.ErrEmailTaken):
		return http.StatusConflict, apierr.CodeEmailTaken
	case errors.Is(err, userdom.ErrInvalidCursor):
		return http.StatusBadRequest, apierr.CodeUserInvalidCursor
	case errors.Is(err, meetingdom.ErrMeetingNotFound):
		return http.StatusNotFound, apierr.CodeMeetingNotFound
	case errors.Is(err, meetingdom.ErrInviteNotFound):
		return http.StatusNotFound, apierr.CodeMeetingInviteNotFound
	case errors.Is(err, meetingdom.ErrInviteInvalid):
		return http.StatusNotFound, apierr.CodeMeetingInviteInvalid
	case errors.Is(err, meetingdom.ErrInviteExhausted):
		return http.StatusConflict, apierr.CodeMeetingInviteExhausted
	case errors.Is(err, meetingdom.ErrMeetingNotLive):
		return http.StatusConflict, apierr.CodeMeetingNotLive
	case errors.Is(err, meetingdom.ErrMeetingEnded):
		return http.StatusGone, apierr.CodeMeetingEnded
	case errors.Is(err, meetingdom.ErrNotOrganizer):
		return http.StatusForbidden, apierr.CodeMeetingOrganizerRequired
	case errors.Is(err, meetingdom.ErrNoActiveParticipant):
		return http.StatusConflict, apierr.CodeMeetingNoParticipant
	case errors.Is(err, meetingdom.ErrProtocolNotReady):
		return http.StatusConflict, apierr.CodeMeetingProtocolNotReady
	case errors.Is(err, meetingdom.ErrProtocolBusy):
		return http.StatusConflict, apierr.CodeMeetingProtocolBusy
	case errors.Is(err, meetingdom.ErrProtocolTemplateNotFound):
		return http.StatusNotFound, apierr.CodeMeetingProtocolTemplateNotFound
	case errors.Is(err, meetingdom.ErrProtocolTemplateNameTaken):
		return http.StatusConflict, apierr.CodeMeetingProtocolTemplateNameTaken
	case errors.Is(err, meetingdom.ErrSTTNotConfigured), errors.Is(err, meetingdom.ErrLLMNotConfigured):
		return http.StatusConflict, apierr.CodeMeetingProviderNotConfigured
	case errors.Is(err, meetingdom.ErrInvalidProviderSettings), errors.Is(err, meetingdom.ErrProviderEncryptionUnavailable):
		return http.StatusBadRequest, apierr.CodeBadRequest
	case errors.Is(err, meetingdom.ErrSourceTaskInvalid):
		return http.StatusBadRequest, apierr.CodeMeetingSourceTaskInvalid
	case errors.Is(err, meetingdom.ErrRecordingNotActive):
		return http.StatusConflict, apierr.CodeMeetingRecordingNotActive
	case errors.Is(err, meetingdom.ErrInvalidMeeting):
		return http.StatusBadRequest, apierr.CodeMeetingInvalid
	case errors.Is(err, imagegendom.ErrNotConfigured):
		return http.StatusConflict, apierr.CodeImageGenNotConfigured
	case errors.Is(err, imagegendom.ErrGenerationFailed):
		return http.StatusBadGateway, apierr.CodeImageGenFailed
	case errors.Is(err, imagegendom.ErrPromptInvalid):
		return http.StatusBadRequest, apierr.CodeImageGenPromptInvalid
	case errors.Is(err, imagegendom.ErrInvalidSettings), errors.Is(err, imagegendom.ErrEncryptionUnavailable):
		return http.StatusBadRequest, apierr.CodeImageGenInvalidSettings
	// --- Error reports (feedback module) ------------------------------------
	case errors.Is(err, feedbackdom.ErrInvalidSettings), errors.Is(err, feedbackdom.ErrEncryptionUnavailable):
		return http.StatusBadRequest, apierr.CodeFeedbackInvalidSettings
	case errors.Is(err, feedbackdom.ErrReportInvalid):
		return http.StatusBadRequest, apierr.CodeFeedbackReportInvalid
	case errors.Is(err, feedbackdom.ErrRateLimited):
		return http.StatusTooManyRequests, apierr.CodeFeedbackRateLimited
	case errors.Is(err, feedbackdom.ErrNotConfigured):
		// The caller's request was well-formed; the installation simply has no
		// SMTP delivery settings yet.
		return http.StatusServiceUnavailable, apierr.CodeFeedbackNotConfigured
	// --- Agent web tools ----------------------------------------------------
	//
	// Only the infrastructure-level failures arrive here as errors. The outcomes a
	// model has to read (empty, blocked, not configured, limited) ride in the
	// response body's status field, so a tool result never forces the agent to
	// interpret an HTTP code. What is mapped below is the administrator's problem
	// (a rejected form, a key this instance cannot decrypt) and the cases where
	// the call itself could not be answered.
	case errors.Is(err, websearchdom.ErrInvalidInput):
		return http.StatusBadRequest, apierr.CodeWebSearchInvalidSettings
	case errors.Is(err, websearchdom.ErrNotConfigured):
		return http.StatusServiceUnavailable, apierr.CodeWebSearchNotConfigured
	case errors.Is(err, websearchdom.ErrDisabled):
		return http.StatusForbidden, apierr.CodeWebSearchDisabled
	case errors.Is(err, websearchdom.ErrBlocked):
		return http.StatusBadGateway, apierr.CodeWebSearchBlocked
	case errors.Is(err, websearchdom.ErrLimited), errors.Is(err, websearchdom.ErrQuotaExceeded):
		return http.StatusTooManyRequests, apierr.CodeWebSearchRateLimited
	case errors.Is(err, websearchdom.ErrNotBound):
		// The binding is a human's decision, so this is a refusal rather than a
		// status the agent can act on — the same rule as rag search.
		return http.StatusForbidden, apierr.CodeForbidden
	case errors.Is(err, websearchdom.ErrQueryRequired),
		errors.Is(err, websearchdom.ErrURLRequired),
		errors.Is(err, websearchdom.ErrKBRequired):
		return http.StatusBadRequest, apierr.CodeBadRequest
	case errors.Is(err, meetingdom.ErrMeetingsDisabled):
		return http.StatusServiceUnavailable, apierr.CodeMeetingsDisabled
	case errors.Is(err, userdom.ErrForbidden):
		return http.StatusForbidden, apierr.CodeForbidden
	case errors.Is(err, userdom.ErrInvalidCurrentPassword):
		return http.StatusUnprocessableEntity, apierr.CodeInvalidCurrentPassword
	case errors.Is(err, userdom.ErrPasswordSetTokenInvalid):
		return http.StatusUnprocessableEntity, apierr.CodePasswordSetTokenInvalid
	case errors.Is(err, attachmentdom.ErrInvalidCursor):
		return http.StatusBadRequest, apierr.CodeBadRequest
	case errors.Is(err, taskdom.ErrInvalidCursor):
		return http.StatusBadRequest, apierr.CodeBadRequest
	case errors.Is(err, roledom.ErrInvalidCursor):
		return http.StatusBadRequest, apierr.CodeBadRequest
	case errors.Is(err, roledom.ErrNotFound):
		return http.StatusNotFound, apierr.CodeRoleNotFound
	case errors.Is(err, roledom.ErrNameTaken):
		return http.StatusConflict, apierr.CodeRoleNameTaken
	case errors.Is(err, roledom.ErrNameInvalid):
		return http.StatusBadRequest, apierr.CodeRoleNameInvalid
	case errors.Is(err, roledom.ErrSystemRole):
		return http.StatusConflict, apierr.CodeRoleIsSystem
	case errors.Is(err, roledom.ErrIsDefault):
		return http.StatusConflict, apierr.CodeRoleIsDefault
	case errors.Is(err, roledom.ErrLastWildcard):
		return http.StatusConflict, apierr.CodeRoleLastAdmin
	case errors.Is(err, roledom.ErrNotAttachable):
		return http.StatusUnprocessableEntity, apierr.CodeRoleNotAttachable
	case errors.Is(err, roledom.ErrNoDefault):
		return http.StatusConflict, apierr.CodeRoleNoDefault
	case errors.Is(err, roledom.ErrRoleRequired):
		return http.StatusBadRequest, apierr.CodeRoleRequired
	case errors.Is(err, roledom.ErrUserNotFound):
		return http.StatusNotFound, apierr.CodeUserNotFound
	case errors.Is(err, accountdom.ErrServiceAccountNotFound), errors.Is(err, roledom.ErrServiceAccountNotFound):
		return http.StatusNotFound, apierr.CodeServiceAccountNotFound
	case errors.Is(err, accountdom.ErrNameInvalid):
		return http.StatusBadRequest, apierr.CodeServiceAccountNameInvalid
	case errors.Is(err, accountdom.ErrDescriptionTooLong):
		return http.StatusBadRequest, apierr.CodeServiceAccountDescriptionTooLong
	case errors.Is(err, roledom.ErrAgentNotFound):
		return http.StatusNotFound, apierr.CodeAgentNotFound
	case errors.Is(err, roledom.ErrProjectNotFound):
		return http.StatusNotFound, apierr.CodeProjectNotFound
	case errors.Is(err, roledom.ErrMemberNotFound):
		return http.StatusNotFound, apierr.CodeProjectMemberNotFound
	case errors.Is(err, projectdom.ErrNotFound):
		return http.StatusNotFound, apierr.CodeProjectNotFound
	case errors.Is(err, projectdom.ErrNameTaken):
		return http.StatusConflict, apierr.CodeProjectNameTaken
	case errors.Is(err, projectdom.ErrNameInvalid):
		return http.StatusBadRequest, apierr.CodeProjectNameInvalid
	case errors.Is(err, projectdom.ErrPrefixTaken):
		return http.StatusConflict, apierr.CodeProjectPrefixTaken
	case errors.Is(err, projectdom.ErrPrefixInvalid):
		return http.StatusBadRequest, apierr.CodeProjectPrefixInvalid
	case errors.Is(err, projectdom.ErrSectionsInvalid):
		return http.StatusBadRequest, apierr.CodeProjectSectionsInvalid
	case errors.Is(err, projectdom.ErrTypeInvalid):
		return http.StatusBadRequest, apierr.CodeProjectTypeInvalid
	case errors.Is(err, projectdom.ErrCrossAccessOpInvalid), errors.Is(err, projectdom.ErrCrossAccessSelf):
		return http.StatusBadRequest, apierr.CodeProjectCrossAccessInvalid
	case errors.Is(err, projectdom.ErrCrossAccessTargetMissing):
		return http.StatusNotFound, apierr.CodeProjectNotFound
	case errors.Is(err, projectdom.ErrCrossAccessNotFound):
		return http.StatusNotFound, apierr.CodeProjectCrossAccessNotFound
	// The allow-list is a super admin's decision, so a site project that reaches
	// past it is refused rather than told to request a permission: nothing the
	// caller can do inside the project changes the answer.
	case errors.Is(err, projectdom.ErrCrossProjectNotAllowed):
		return http.StatusForbidden, apierr.CodeCrossProjectAccessDenied
	case errors.Is(err, ssodom.ErrProviderNotFound):
		return http.StatusNotFound, apierr.CodeSSOProviderNotFound
	case errors.Is(err, ssodom.ErrSlugTaken):
		return http.StatusConflict, apierr.CodeSSOProviderSlugTaken
	case errors.Is(err, ssodom.ErrInvalidProvider):
		return http.StatusBadRequest, apierr.CodeSSOProviderInvalid
	case errors.Is(err, ssodom.ErrDiscoveryFailed):
		return http.StatusBadRequest, apierr.CodeSSODiscoveryFailed
	case errors.Is(err, settingsdom.ErrInvalidColor):
		return http.StatusBadRequest, apierr.CodeBadRequest
	case errors.Is(err, settingsdom.ErrBrandNameTooLong):
		return http.StatusBadRequest, apierr.CodeBadRequest
	case errors.Is(err, llmcatalogdom.ErrInvalidOverrides):
		return http.StatusBadRequest, apierr.CodeBadRequest
	case errors.Is(err, embeddingdom.ErrUnknownProvider),
		errors.Is(err, embeddingdom.ErrUnknownModel),
		errors.Is(err, embeddingdom.ErrBaseURLRequired),
		errors.Is(err, embeddingdom.ErrInvalidBaseURL),
		errors.Is(err, embeddingdom.ErrAPIKeyRequired),
		errors.Is(err, embeddingdom.ErrEncryptionUnavailable),
		errors.Is(err, embeddingdom.ErrEmptyInput):
		return http.StatusBadRequest, apierr.CodeBadRequest
	case errors.Is(err, projectdom.ErrInvalidMemberCursor):
		return http.StatusBadRequest, apierr.CodeBadRequest
	case errors.Is(err, projectdom.ErrMemberNotFound):
		return http.StatusNotFound, apierr.CodeProjectMemberNotFound
	case errors.Is(err, projectdom.ErrMemberAlreadyAdded):
		return http.StatusConflict, apierr.CodeProjectMemberAlreadyAdded
	case errors.Is(err, projectdom.ErrAgentNotInvitable):
		return http.StatusConflict, apierr.CodeProjectAgentNotInvitable
	case errors.Is(err, taskdom.ErrVersionConflict), errors.Is(err, sprintdom.ErrVersionConflict), errors.Is(err, docdom.ErrVersionConflict):
		return http.StatusPreconditionFailed, apierr.CodeVersionConflict
	case errors.Is(err, taskdom.ErrTaskNotFound):
		return http.StatusNotFound, apierr.CodeTaskNotFound
	case errors.Is(err, taskdom.ErrTaskTitleInvalid):
		return http.StatusBadRequest, apierr.CodeTaskTitleInvalid
	case errors.Is(err, taskdom.ErrEpicCannotHaveParent):
		return http.StatusBadRequest, apierr.CodeEpicCannotHaveParent
	case errors.Is(err, taskdom.ErrTaskCannotBeOwnParent):
		return http.StatusBadRequest, apierr.CodeTaskCannotBeOwnParent
	case errors.Is(err, taskdom.ErrTaskParentCycleDetected):
		return http.StatusBadRequest, apierr.CodeTaskParentCycleDetected
	case errors.Is(err, taskdom.ErrTaskParentNotInProject):
		return http.StatusBadRequest, apierr.CodeTaskParentNotInProject
	case errors.Is(err, taskdom.ErrTaskRefNotInProject):
		return http.StatusBadRequest, apierr.CodeTaskRefNotInProject
	case errors.Is(err, taskdom.ErrTaskAssignmentModeInvalid):
		return http.StatusBadRequest, apierr.CodeTaskAssignmentModeInvalid
	case errors.Is(err, taskdom.ErrTaskDueTimeInvalid):
		return http.StatusBadRequest, apierr.CodeTaskDueTimeInvalid
	case errors.Is(err, taskdom.ErrTypeNotFound):
		return http.StatusNotFound, apierr.CodeTaskTypeNotFound
	case errors.Is(err, taskdom.ErrTypeNameInvalid):
		return http.StatusBadRequest, apierr.CodeTaskTypeNameInvalid
	case errors.Is(err, taskdom.ErrTypeIsSystem):
		return http.StatusForbidden, apierr.CodeTaskTypeIsSystem
	case errors.Is(err, taskdom.ErrTypeNameReserved):
		return http.StatusConflict, apierr.CodeTaskTypeNameReserved
	case errors.Is(err, taskdom.ErrTypeIsDefault):
		return http.StatusConflict, apierr.CodeTaskTypeIsDefault
	case errors.Is(err, taskdom.ErrStatusNotFound):
		return http.StatusNotFound, apierr.CodeTaskStatusNotFound
	case errors.Is(err, taskdom.ErrStatusNameInvalid):
		return http.StatusBadRequest, apierr.CodeTaskStatusNameInvalid
	case errors.Is(err, taskdom.ErrStatusCategoryInvalid):
		return http.StatusBadRequest, apierr.CodeTaskStatusCategoryInvalid
	case errors.Is(err, taskdom.ErrStatusReorderInvalid):
		return http.StatusBadRequest, apierr.CodeTaskStatusReorderInvalid
	case errors.Is(err, taskdom.ErrStatusInUseByAutomation):
		return http.StatusConflict, apierr.CodeTaskStatusInUseByAutomation
	case errors.Is(err, taskdom.ErrStatusIsDefault):
		return http.StatusConflict, apierr.CodeTaskStatusIsDefault
	case errors.Is(err, sprintdom.ErrSprintNotFound):
		return http.StatusNotFound, apierr.CodeSprintNotFound
	case errors.Is(err, sprintdom.ErrSprintNameInvalid):
		return http.StatusBadRequest, apierr.CodeSprintNameInvalid
	case errors.Is(err, sprintdom.ErrSprintStatusInvalid):
		return http.StatusBadRequest, apierr.CodeSprintStatusInvalid
	case errors.Is(err, sprintdom.ErrSprintDateRangeInvalid):
		return http.StatusBadRequest, apierr.CodeSprintDateRangeInvalid
	case errors.Is(err, sprintdom.ErrSprintAlreadyComplete):
		return http.StatusConflict, apierr.CodeSprintAlreadyComplete
	case errors.Is(err, sprintdom.ErrViewNotFound):
		return http.StatusNotFound, apierr.CodeViewNotFound
	case errors.Is(err, sprintdom.ErrViewNameInvalid):
		return http.StatusBadRequest, apierr.CodeViewNameInvalid
	case errors.Is(err, sprintdom.ErrViewTypeInvalid):
		return http.StatusBadRequest, apierr.CodeViewTypeInvalid
	case errors.Is(err, sprintdom.ErrViewIsLastView):
		return http.StatusConflict, apierr.CodeViewIsLastView
	case errors.Is(err, sprintdom.ErrViewReorderInvalid):
		return http.StatusBadRequest, apierr.CodeViewReorderInvalid
	case errors.Is(err, sprintdom.ErrViewPluginConfigRequired):
		return http.StatusBadRequest, apierr.CodeViewPluginConfigRequired
	case errors.Is(err, taskdom.ErrCustomFieldNotFound):
		return http.StatusNotFound, apierr.CodeCustomFieldNotFound
	case errors.Is(err, taskdom.ErrCustomFieldKeyInvalid):
		return http.StatusBadRequest, apierr.CodeCustomFieldKeyInvalid
	case errors.Is(err, taskdom.ErrCustomFieldKeyTaken):
		return http.StatusConflict, apierr.CodeCustomFieldKeyTaken
	case errors.Is(err, taskdom.ErrCustomFieldTypeInvalid):
		return http.StatusBadRequest, apierr.CodeCustomFieldTypeInvalid
	case errors.Is(err, taskdom.ErrCustomFieldNameInvalid):
		return http.StatusBadRequest, apierr.CodeCustomFieldNameInvalid
	case errors.Is(err, attachmentdom.ErrFileNotFound):
		return http.StatusNotFound, apierr.CodeFileNotFound
	case errors.Is(err, attachmentdom.ErrAttachmentNotFound):
		return http.StatusNotFound, apierr.CodeAttachmentNotFound
	case errors.Is(err, attachmentdom.ErrTaskNotInProject):
		return http.StatusNotFound, apierr.CodeTaskNotFound
	case errors.Is(err, attachmentdom.ErrDocNotInProject):
		return http.StatusNotFound, apierr.CodeDocNotFound
	case errors.Is(err, attachmentdom.ErrUploadNotPending):
		return http.StatusConflict, apierr.CodeUploadNotPending
	case errors.Is(err, attachmentdom.ErrFileSizeZero),
		errors.Is(err, attachmentdom.ErrFileNameEmpty),
		errors.Is(err, attachmentdom.ErrContentTypeEmpty):
		return http.StatusBadRequest, apierr.CodeAttachmentInvalid
	case errors.Is(err, attachmentdom.ErrDocFileMismatch):
		return http.StatusNotFound, apierr.CodeFileNotFound
	case errors.Is(err, attachmentdom.ErrMultipartUploadIDRequired):
		return http.StatusBadRequest, apierr.CodeMultipartUploadIDRequired
	case errors.Is(err, attachmentdom.ErrNotMultipartUpload):
		return http.StatusBadRequest, apierr.CodeNotMultipartUpload
	case errors.Is(err, attachmentdom.ErrUploadIDMismatch):
		return http.StatusBadRequest, apierr.CodeUploadIDMismatch
	case errors.Is(err, attachmentdom.ErrMultipartPartsEmpty):
		return http.StatusBadRequest, apierr.CodeMultipartPartsEmpty
	case errors.Is(err, attachmentdom.ErrAvatarTooLarge),
		errors.Is(err, attachmentdom.ErrAvatarContentTypeInvalid),
		errors.Is(err, attachmentdom.ErrAvatarDecodeFailed),
		errors.Is(err, attachmentdom.ErrAvatarDimensionsTooLarge):
		return http.StatusBadRequest, apierr.CodeAttachmentInvalid
	case errors.Is(err, attachmentdom.ErrAvatarOwnerMismatch):
		return http.StatusNotFound, apierr.CodeFileNotFound
	case errors.Is(err, attachmentdom.ErrAttachmentContentTooLarge),
		errors.Is(err, attachmentdom.ErrAttachmentTooLarge):
		return http.StatusRequestEntityTooLarge, apierr.CodeAttachmentTooLarge
	case errors.Is(err, attachmentdom.ErrAttachmentTypeBlocked):
		return http.StatusUnsupportedMediaType, apierr.CodeAttachmentTypeBlocked
	case errors.Is(err, attachmentdom.ErrAttachmentQuotaExceeded):
		return http.StatusRequestEntityTooLarge, apierr.CodeAttachmentQuotaExceeded
	case errors.Is(err, attachmentdom.ErrAttachmentNotAuthor):
		return http.StatusForbidden, apierr.CodeAttachmentNotAuthor
	case errors.Is(err, taskdom.ErrActivityNotFound):
		return http.StatusNotFound, apierr.CodeActivityNotFound
	case errors.Is(err, taskdom.ErrActivityForbidden):
		return http.StatusForbidden, apierr.CodeActivityForbidden
	case errors.Is(err, taskdom.ErrActivityNotAComment):
		return http.StatusBadRequest, apierr.CodeActivityNotAComment
	case errors.Is(err, taskdom.ErrCommentContentInvalid):
		return http.StatusBadRequest, apierr.CodeCommentContentInvalid
	case errors.Is(err, taskdom.ErrCommentActorUnidentified):
		return http.StatusBadRequest, apierr.CodeCommentActorUnidentified
	case errors.Is(err, taskdom.ErrTaskLinkNotFound):
		return http.StatusNotFound, apierr.CodeTaskLinkNotFound
	case errors.Is(err, taskdom.ErrTaskLinkSelf):
		return http.StatusBadRequest, apierr.CodeTaskLinkSelf
	case errors.Is(err, taskdom.ErrTaskLinkDuplicate):
		return http.StatusConflict, apierr.CodeTaskLinkDuplicate
	case errors.Is(err, taskdom.ErrTaskLinkCrossProject):
		return http.StatusBadRequest, apierr.CodeTaskLinkCrossProject
	case errors.Is(err, environmentdom.ErrInvalidCursor):
		return http.StatusBadRequest, apierr.CodeBadRequest
	case errors.Is(err, agentdom.ErrInvalidCursor):
		return http.StatusBadRequest, apierr.CodeBadRequest
	case errors.Is(err, sprintdom.ErrInvalidCursor):
		return http.StatusBadRequest, apierr.CodeBadRequest
	case errors.Is(err, apikeydom.ErrInvalidCursor):
		return http.StatusBadRequest, apierr.CodeBadRequest
	case errors.Is(err, accountdom.ErrInvalidCursor):
		return http.StatusBadRequest, apierr.CodeBadRequest
	case errors.Is(err, automationdom.ErrInvalidCursor):
		return http.StatusBadRequest, apierr.CodeBadRequest
	case errors.Is(err, activitydom.ErrInvalidCursor):
		return http.StatusBadRequest, apierr.CodeBadRequest
	case errors.Is(err, docdom.ErrInvalidCursor):
		return http.StatusBadRequest, apierr.CodeBadRequest
	case errors.Is(err, docdom.ErrTooManyDocIDs):
		return http.StatusBadRequest, apierr.CodeBadRequest
	case errors.Is(err, docdom.ErrDocNotFound):
		return http.StatusNotFound, apierr.CodeDocNotFound
	case errors.Is(err, docdom.ErrDocTitleInvalid):
		return http.StatusBadRequest, apierr.CodeDocTitleInvalid
	case errors.Is(err, docdom.ErrDocLocked):
		return http.StatusConflict, apierr.CodeDocLocked
	case errors.Is(err, docdom.ErrDocLockNeedsSource):
		return http.StatusBadRequest, apierr.CodeDocLockNeedsSource
	case errors.Is(err, docdom.ErrDocPathInvalid):
		return http.StatusBadRequest, apierr.CodeDocPathInvalid
	case errors.Is(err, docdom.ErrDocPathIsFolder):
		return http.StatusConflict, apierr.CodeDocPathIsFolder
	case errors.Is(err, docdom.ErrDocPathChanged):
		return http.StatusConflict, apierr.CodeDocPathChanged
	case errors.Is(err, docdom.ErrDocSourceInvalid):
		return http.StatusBadRequest, apierr.CodeDocSourceInvalid
	case errors.Is(err, docdom.ErrFolderNotFound):
		return http.StatusNotFound, apierr.CodeDocFolderNotFound
	case errors.Is(err, docdom.ErrFolderNameInvalid):
		return http.StatusBadRequest, apierr.CodeDocFolderNameInvalid
	case errors.Is(err, docdom.ErrFolderNotInProject):
		return http.StatusBadRequest, apierr.CodeDocFolderNotInProject
	case errors.Is(err, docdom.ErrFolderSelfParent):
		return http.StatusBadRequest, apierr.CodeDocFolderSelfParent
	case errors.Is(err, docdom.ErrFolderCycle):
		return http.StatusBadRequest, apierr.CodeDocFolderCycle
	case errors.Is(err, docdom.ErrSnapshotNotFound):
		return http.StatusNotFound, apierr.CodeDocSnapshotNotFound
	case errors.Is(err, docdom.ErrActivityNotFound):
		return http.StatusNotFound, apierr.CodeDocActivityNotFound
	case errors.Is(err, docdom.ErrActivityForbidden):
		return http.StatusForbidden, apierr.CodeDocActivityForbidden
	case errors.Is(err, docdom.ErrActivityNotAComment):
		return http.StatusBadRequest, apierr.CodeDocActivityNotAComment
	case errors.Is(err, docdom.ErrCommentContentInvalid):
		return http.StatusBadRequest, apierr.CodeDocCommentContentInvalid
	case errors.Is(err, docdom.ErrCommentActorUnidentified):
		return http.StatusBadRequest, apierr.CodeDocCommentActorUnidentified
	case errors.Is(err, notificationdom.ErrNotificationNotFound):
		return http.StatusNotFound, apierr.CodeNotificationNotFound
	case errors.Is(err, notificationdom.ErrInvalidCursor):
		return http.StatusBadRequest, apierr.CodeNotificationInvalidCursor
	case errors.Is(err, apikeydom.ErrNotFound):
		return http.StatusNotFound, apierr.CodeAPIKeyNotFound
	case errors.Is(err, apikeydom.ErrRevoked):
		return http.StatusUnauthorized, apierr.CodeAPIKeyRevoked
	case errors.Is(err, apikeydom.ErrExpired):
		return http.StatusUnauthorized, apierr.CodeAPIKeyExpired
	case errors.Is(err, apikeydom.ErrNameInvalid):
		return http.StatusBadRequest, apierr.CodeAPIKeyNameInvalid
	case errors.Is(err, apikeydom.ErrNameTooLong):
		return http.StatusBadRequest, apierr.CodeAPIKeyNameTooLong
	case errors.Is(err, apikeydom.ErrForbidden):
		return http.StatusForbidden, apierr.CodeForbidden
	case errors.Is(err, pluginom.ErrNotFound):
		return http.StatusNotFound, apierr.CodePluginNotFound
	case errors.Is(err, pluginom.ErrNameTaken):
		return http.StatusConflict, apierr.CodePluginNameTaken
	// --- Agent errors -------------------------------------------------------
	case errors.Is(err, agentdom.ErrAgentNotFound):
		return http.StatusNotFound, apierr.CodeAgentNotFound
	case errors.Is(err, agentdom.ErrAgentHandleTaken):
		return http.StatusConflict, apierr.CodeAgentHandleTaken
	case errors.Is(err, agentdom.ErrAgentHandleInvalid):
		return http.StatusBadRequest, apierr.CodeAgentHandleInvalid
	case errors.Is(err, agentdom.ErrAgentNameInvalid):
		return http.StatusBadRequest, apierr.CodeAgentNameInvalid
	case errors.Is(err, agentdom.ErrAgentTypeInvalid):
		return http.StatusBadRequest, apierr.CodeAgentTypeInvalid
	case errors.Is(err, agentdom.ErrACPProviderInvalid):
		return http.StatusBadRequest, apierr.CodeAgentACPProviderInvalid
	case errors.Is(err, agentdom.ErrACPCommandRequired):
		return http.StatusBadRequest, apierr.CodeAgentACPCommandRequired
	case errors.Is(err, agentdom.ErrACPModelInvalid):
		return http.StatusBadRequest, apierr.CodeAgentACPModelInvalid
	case errors.Is(err, agentdom.ErrChatAgentLLMRequired):
		return http.StatusBadRequest, apierr.CodeAgentChatLLMRequired
	case errors.Is(err, agentdom.ErrCodeInterpreterRequiresChatAgent):
		return http.StatusBadRequest, apierr.CodeAgentCodeInterpreterRequiresChat
	case errors.Is(err, agentdom.ErrFieldNotSupportedForAgentType):
		return http.StatusBadRequest, apierr.CodeAgentFieldNotSupportedForType
	case errors.Is(err, agentdom.ErrMCPServerNotFound):
		return http.StatusNotFound, apierr.CodeAgentMCPServerNotFound
	case errors.Is(err, agentdom.ErrSkillNotFound):
		return http.StatusNotFound, apierr.CodeAgentSkillNotFound
	case errors.Is(err, agentdom.ErrSkillNameReserved):
		return http.StatusBadRequest, apierr.CodeAgentSkillNameReserved
	case errors.Is(err, agentdom.ErrSkillNameInvalid):
		return http.StatusBadRequest, apierr.CodeAgentSkillNameInvalid
	case errors.Is(err, agentdom.ErrSkillAlreadyAttached):
		return http.StatusConflict, apierr.CodeAgentSkillAlreadyAttached
	case errors.Is(err, skillpkgdom.ErrNotFound):
		return http.StatusNotFound, apierr.CodeSkillPackageNotFound
	case errors.Is(err, skillpkgdom.ErrManifestInvalid):
		return http.StatusBadRequest, apierr.CodeSkillPackageManifestInvalid
	case errors.Is(err, skillpkgdom.ErrManifestMissing):
		return http.StatusBadRequest, apierr.CodeSkillPackageManifestMissing
	case errors.Is(err, skillpkgdom.ErrTooLarge):
		return http.StatusRequestEntityTooLarge, apierr.CodeSkillPackageTooLarge
	case errors.Is(err, skillpkgdom.ErrUnsupportedSource):
		return http.StatusBadRequest, apierr.CodeSkillPackageSourceUnsupported
	case errors.Is(err, skillpkgdom.ErrFetchFailed):
		return http.StatusBadRequest, apierr.CodeSkillPackageFetchFailed
	case errors.Is(err, skillpkgdom.ErrNameReserved):
		return http.StatusBadRequest, apierr.CodeSkillPackageNameReserved
	case errors.Is(err, skillpkgdom.ErrEmpty):
		return http.StatusBadRequest, apierr.CodeSkillPackageEmpty
	case errors.Is(err, skillpkgdom.ErrInUse):
		return http.StatusConflict, apierr.CodeSkillPackageInUse
	case errors.Is(err, agentdom.ErrMemoryNotFound):
		return http.StatusNotFound, apierr.CodeAgentMemoryNotFound
	case errors.Is(err, agentdom.ErrMemoryContentInvalid):
		return http.StatusBadRequest, apierr.CodeAgentMemoryContentInvalid
	case errors.Is(err, agentdom.ErrMemoryFileNotFound):
		return http.StatusNotFound, apierr.CodeAgentMemoryFileNotFound
	case errors.Is(err, agentdom.ErrMemoryFileCountExceeded):
		return http.StatusBadRequest, apierr.CodeAgentMemoryFileCountExceeded
	case errors.Is(err, agentdom.ErrMemoryFilesUnsupported):
		return http.StatusNotImplemented, apierr.CodeAgentMemoryFilesUnsupported
	case errors.Is(err, agentdom.ErrNotSupportedForACPAgent):
		return http.StatusBadRequest, apierr.CodeAgentNotSupportedForACPAgent
	case errors.Is(err, agentdom.ErrConversationNotFound):
		return http.StatusNotFound, apierr.CodeAgentConversationNotFound
	case errors.Is(err, agentdom.ErrConversationNotRunning):
		return http.StatusConflict, apierr.CodeAgentConversationNotRunning
	case errors.Is(err, agentdom.ErrConversationAlreadyStopped):
		return http.StatusConflict, apierr.CodeAgentConversationAlreadyStopped
	case errors.Is(err, agentdom.ErrConversationBusy):
		return http.StatusConflict, apierr.CodeAgentConversationBusy
	case errors.Is(err, agentdom.ErrConversationNotRegenerable):
		return http.StatusConflict, apierr.CodeAgentConversationNotRegenerable
	case errors.Is(err, agentdom.ErrConversationInvalidCursor):
		return http.StatusBadRequest, apierr.CodeAgentConversationInvalidCursor
	case errors.Is(err, agentdom.ErrConversationEventInvalidCursor):
		return http.StatusBadRequest, apierr.CodeAgentConversationEventInvalidCursor
	case errors.Is(err, agentdom.ErrChatSessionNotFound):
		return http.StatusNotFound, apierr.CodeAgentChatSessionNotFound
	case errors.Is(err, agentdom.ErrEnvVarNotFound):
		return http.StatusNotFound, apierr.CodeAgentEnvVarNotFound
	case errors.Is(err, agentdom.ErrEnvVarKeyTaken):
		return http.StatusConflict, apierr.CodeAgentEnvVarKeyTaken
	case errors.Is(err, agentdom.ErrEnvVarKeyInvalid):
		return http.StatusBadRequest, apierr.CodeAgentEnvVarKeyInvalid
	case errors.Is(err, agentdom.ErrEnvVarKeyReserved):
		return http.StatusBadRequest, apierr.CodeAgentEnvVarKeyReserved
	case errors.Is(err, agentdom.ErrDefaultEnvironmentInvalid):
		return http.StatusBadRequest, apierr.CodeAgentDefaultEnvironmentInvalid
	case errors.Is(err, agentdom.ErrDefaultFolderInvalid):
		return http.StatusBadRequest, apierr.CodeAgentDefaultFolderInvalid
	case errors.Is(err, agentdom.ErrParallelismLimitRequiresIsolatedSandbox):
		return http.StatusBadRequest, apierr.CodeAgentParallelismLimitUnsupported
	case errors.Is(err, agentdom.ErrOnBusyInvalid):
		return http.StatusBadRequest, apierr.CodeAgentOnBusyInvalid
	case errors.Is(err, agentdom.ErrCLIProviderInvalid):
		return http.StatusBadRequest, apierr.CodeAgentCLIProviderInvalid
	case errors.Is(err, agentdom.ErrCLIAuthModeInvalid):
		return http.StatusBadRequest, apierr.CodeAgentCLIAuthModeInvalid
	case errors.Is(err, agentdom.ErrCLIProviderNoAPIKeyAuth):
		return http.StatusBadRequest, apierr.CodeAgentCLIProviderNoAPIKeyAuth
	case errors.Is(err, agentdom.ErrDefaultEnvironmentRequiredForCLIProvider):
		return http.StatusBadRequest, apierr.CodeAgentDefaultEnvironmentRequiredForCLIProvider
	case errors.Is(err, agentdom.ErrCLIProviderNotSupportedForGlobalAgents):
		return http.StatusBadRequest, apierr.CodeAgentCLIProviderNotSupportedForGlobalAgents
	case errors.Is(err, agentdom.ErrAgentNotProviderCLI):
		return http.StatusBadRequest, apierr.CodeAgentNotProviderCLI
	case errors.Is(err, agentdom.ErrRagModeInvalid):
		return http.StatusBadRequest, apierr.CodeAgentRagModeInvalid
	// --- Git integration errors ---------------------------------------------
	case errors.Is(err, gitdom.ErrNotFound):
		return http.StatusNotFound, apierr.CodeGitNotFound
	case errors.Is(err, gitdom.ErrAlreadyLinked):
		return http.StatusConflict, apierr.CodeGitAlreadyLinked
	case errors.Is(err, gitdom.ErrDescriptionTooLong):
		return http.StatusBadRequest, apierr.CodeGitDescriptionTooLong
	case errors.Is(err, gitdom.ErrIdentityExists):
		return http.StatusConflict, apierr.CodeGitIdentityExists
	case errors.Is(err, gitdom.ErrIdentityRequired):
		return http.StatusConflict, apierr.CodeGitIdentityRequired
	case errors.Is(err, gitdom.ErrSetupExpired):
		return http.StatusBadRequest, apierr.CodeGitSetupInvalid
	case errors.Is(err, gitdom.ErrPublicURLRequired):
		return http.StatusUnprocessableEntity, apierr.CodeGitPublicURLRequired
	case errors.Is(err, gitdom.ErrInvalidReturnURL):
		return http.StatusBadRequest, apierr.CodeBadRequest
	case errors.Is(err, gitdom.ErrNoIdentity):
		return http.StatusConflict, apierr.CodeGitNoIdentity
	case errors.Is(err, gitdom.ErrAccessNotGranted):
		return http.StatusConflict, apierr.CodeGitAccessNotGranted
	case errors.Is(err, gitdom.ErrNotVisible):
		return http.StatusConflict, apierr.CodeGitRepositoryNotVisible
	case errors.Is(err, gitdom.ErrProviderUnavailable):
		return http.StatusServiceUnavailable, apierr.CodeGitProviderUnavailable
	case errors.Is(err, gitdom.ErrInvalidSignature):
		return http.StatusUnauthorized, apierr.CodeUnauthenticated
	case errors.Is(err, gitdom.ErrInvalidInput), errors.Is(err, gitdom.ErrUnsupported):
		return http.StatusBadRequest, apierr.CodeBadRequest
	case errors.Is(err, gitdom.ErrRateLimited):
		return http.StatusTooManyRequests, apierr.CodeTooManyRequests
	// --- Environment errors -------------------------------------------------
	case errors.Is(err, environmentdom.ErrEnvironmentNotFound):
		return http.StatusNotFound, apierr.CodeEnvironmentNotFound
	case errors.Is(err, environmentdom.ErrEnvironmentSlugTaken):
		return http.StatusConflict, apierr.CodeEnvironmentSlugTaken
	case errors.Is(err, environmentdom.ErrEnvironmentNameInvalid):
		return http.StatusBadRequest, apierr.CodeEnvironmentNameInvalid
	case errors.Is(err, environmentdom.ErrEnvironmentNotRunning):
		return http.StatusConflict, apierr.CodeEnvironmentNotRunning
	case errors.Is(err, environmentdom.ErrEnvironmentBusy):
		return http.StatusConflict, apierr.CodeEnvironmentBusy
	case errors.Is(err, environmentdom.ErrEnvironmentCPULimitInvalid):
		return http.StatusBadRequest, apierr.CodeEnvironmentCPULimitInvalid
	case errors.Is(err, environmentdom.ErrEnvironmentMemoryLimitInvalid):
		return http.StatusBadRequest, apierr.CodeEnvironmentMemoryLimitInvalid
	case errors.Is(err, environmentdom.ErrFolderNotFound):
		return http.StatusNotFound, apierr.CodeEnvironmentFolderNotFound
	case errors.Is(err, environmentdom.ErrFolderPathTaken):
		return http.StatusConflict, apierr.CodeEnvironmentFolderPathTaken
	case errors.Is(err, environmentdom.ErrFolderPathInvalid):
		return http.StatusBadRequest, apierr.CodeEnvironmentFolderPathInvalid
	case errors.Is(err, environmentdom.ErrSSHKeyNotFound):
		return http.StatusNotFound, apierr.CodeEnvironmentSSHKeyNotFound
	case errors.Is(err, environmentdom.ErrSSHKeyInvalid):
		return http.StatusBadRequest, apierr.CodeEnvironmentSSHKeyInvalid
	case errors.Is(err, environmentdom.ErrSSHKeyFingerprintTaken):
		return http.StatusConflict, apierr.CodeEnvironmentSSHKeyFingerprintTaken
	case errors.Is(err, environmentdom.ErrPortForwardNotFound):
		return http.StatusNotFound, apierr.CodeEnvironmentPortForwardNotFound
	case errors.Is(err, environmentdom.ErrPortForwardContainerPortInvalid):
		return http.StatusBadRequest, apierr.CodeEnvironmentPortForwardContainerPortInvalid
	case errors.Is(err, environmentdom.ErrPortForwardContainerPortTaken):
		return http.StatusConflict, apierr.CodeEnvironmentPortForwardContainerPortTaken
	// --- Site errors (the Sites section — Astro sites of a project) -----------
	case errors.Is(err, sitedom.ErrSiteNotFound):
		return http.StatusNotFound, apierr.CodeSiteNotFound
	case errors.Is(err, sitedom.ErrSiteSlugTaken):
		return http.StatusConflict, apierr.CodeSiteSlugTaken
	case errors.Is(err, sitedom.ErrSiteNameInvalid):
		return http.StatusBadRequest, apierr.CodeSiteNameInvalid
	case errors.Is(err, sitedom.ErrSiteSlugInvalid):
		return http.StatusBadRequest, apierr.CodeSiteSlugInvalid
	case errors.Is(err, sitedom.ErrStarterUnsupported):
		return http.StatusBadRequest, apierr.CodeStarterUnsupported
	case errors.Is(err, sitedom.ErrSiteNotReady):
		return http.StatusConflict, apierr.CodeSiteNotReady
	case errors.Is(err, sitedom.ErrSiteNotRetryable):
		return http.StatusConflict, apierr.CodeSiteNotRetryable
	case errors.Is(err, sitedom.ErrSiteHostingModeInvalid):
		return http.StatusBadRequest, apierr.CodeSiteHostingModeInvalid
	case errors.Is(err, sitedom.ErrSiteDomainInvalid):
		return http.StatusBadRequest, apierr.CodeSiteDomainInvalid
	case errors.Is(err, sitedom.ErrSitePublicURLInvalid):
		return http.StatusBadRequest, apierr.CodeSitePublicURLInvalid
	case errors.Is(err, sitedom.ErrSiteHostingUnavailable):
		return http.StatusServiceUnavailable, apierr.CodeSiteHostingUnavailable
	case errors.Is(err, sitedom.ErrSiteDomainConnectUnsupported):
		return http.StatusConflict, apierr.CodeSiteDomainConnectUnsupported
	case errors.Is(err, sitedom.ErrSSHWebServerUnavailable):
		return http.StatusServiceUnavailable, apierr.CodeSSHWebServerUnavailable
	case errors.Is(err, sitedom.ErrSSHWebServerUndetected):
		return http.StatusUnprocessableEntity, apierr.CodeSSHWebServerUndetected
	case errors.Is(err, sitedom.ErrSSHWebServerSetupFailed):
		return http.StatusBadGateway, apierr.CodeSSHWebServerSetupFailed
	case errors.Is(err, sitedom.ErrPublishTargetNotFound):
		return http.StatusNotFound, apierr.CodePublishTargetNotFound
	case errors.Is(err, sitedom.ErrPublishTargetNameTaken):
		return http.StatusConflict, apierr.CodePublishTargetNameTaken
	case errors.Is(err, sitedom.ErrPublishTargetNameInvalid):
		return http.StatusBadRequest, apierr.CodePublishTargetNameInvalid
	case errors.Is(err, sitedom.ErrPublishTargetKindInvalid):
		return http.StatusBadRequest, apierr.CodePublishTargetKindInvalid
	case errors.Is(err, sitedom.ErrPublishTargetConfigInvalid):
		return http.StatusBadRequest, apierr.CodePublishTargetConfigInvalid
	case errors.Is(err, sitedom.ErrDeployNotFound):
		return http.StatusNotFound, apierr.CodeDeployNotFound
	case errors.Is(err, sitedom.ErrDeployNotRollbackable):
		return http.StatusConflict, apierr.CodeDeployNotRollbackable
	case errors.Is(err, sitedom.ErrPublishFailed):
		return http.StatusBadGateway, apierr.CodePublishFailed
	case errors.Is(err, sitedom.ErrPublishTargetRequired):
		return http.StatusBadRequest, apierr.CodePublishTargetRequired
	case errors.Is(err, sitedom.ErrLeadIntakeUnavailable):
		return http.StatusServiceUnavailable, apierr.CodeSiteLeadsUnavailable
	case errors.Is(err, sitedom.ErrLeadRoutingTargetForbidden):
		return http.StatusForbidden, apierr.CodeLeadRoutingTargetForbidden
	// Routing past the allow-list is the project's refusal, not the caller's: the
	// same code an agent's cross-project task write answers with, so one screen
	// message covers both.
	case errors.Is(err, sitedom.ErrLeadRoutingTargetNotAllowed):
		return http.StatusForbidden, apierr.CodeCrossProjectAccessDenied
	case errors.Is(err, sitedom.ErrLeadAssigneeInvalid):
		return http.StatusUnprocessableEntity, apierr.CodeLeadAssigneeInvalid
	case errors.Is(err, sitedom.ErrLeadTaskTypeInvalid):
		return http.StatusUnprocessableEntity, apierr.CodeLeadTaskTypeInvalid
	case errors.Is(err, sitedom.ErrLeadDueDaysInvalid):
		return http.StatusUnprocessableEntity, apierr.CodeLeadDueDaysInvalid
	case errors.Is(err, sitedom.ErrLeadNotifyEmailsInvalid):
		return http.StatusUnprocessableEntity, apierr.CodeLeadNotifyEmailsInvalid
	case errors.Is(err, sitedom.ErrLeadNotifyMailboxMissing):
		return http.StatusUnprocessableEntity, apierr.CodeLeadNotifyMailboxMissing
	case errors.Is(err, sitedom.ErrContentCollectionNotFound):
		return http.StatusNotFound, apierr.CodeContentCollectionNotFound
	case errors.Is(err, sitedom.ErrContentPathInvalid):
		return http.StatusBadRequest, apierr.CodeContentPathInvalid
	case errors.Is(err, sitedom.ErrContentEntryInvalid):
		return http.StatusUnprocessableEntity, apierr.CodeContentEntryInvalid
	case errors.Is(err, sitedom.ErrContentExecFailed):
		return http.StatusBadGateway, apierr.CodeContentExecFailed
	case errors.Is(err, sitedom.ErrPreviewFailed):
		return http.StatusBadGateway, apierr.CodePreviewFailed
	case errors.Is(err, sitedom.ErrSiteImageInvalid):
		return http.StatusBadRequest, apierr.CodeSiteImageInvalid
	case errors.Is(err, sitedom.ErrSiteImageTooLarge):
		return http.StatusBadRequest, apierr.CodeSiteImageTooLarge
	case errors.Is(err, sitedom.ErrSiteImageNotFound):
		return http.StatusNotFound, apierr.CodeSiteImageNotFound
	case errors.Is(err, sitedom.ErrSiteImageMetadataInvalid):
		return http.StatusBadRequest, apierr.CodeSiteImageMetadataInvalid
	case errors.Is(err, sitedom.ErrSiteImageGenUnavailable):
		return http.StatusServiceUnavailable, apierr.CodeImageGenNotConfigured
	case errors.Is(err, sitedom.ErrSiteImageGenFailed):
		return http.StatusBadGateway, apierr.CodeImageGenFailed
	case errors.Is(err, sitedom.ErrSiteRepositoryNotLinked):
		return http.StatusBadRequest, apierr.CodeSiteNoRepository
	// --- Site import errors (slice L, decision 13) -----------------------------
	case errors.Is(err, sitedom.ErrImportURLInvalid):
		return http.StatusBadRequest, apierr.CodeSiteImportURLInvalid
	case errors.Is(err, sitedom.ErrImportUnreachable):
		return http.StatusBadGateway, apierr.CodeSiteImportUnreachable
	case errors.Is(err, sitedom.ErrImportNothingDiscovered):
		return http.StatusUnprocessableEntity, apierr.CodeSiteImportNothingDiscovered
	case errors.Is(err, sitedom.ErrImportBlockedByRobots):
		return http.StatusForbidden, apierr.CodeSiteImportRobotsBlocked
	case errors.Is(err, sitedom.ErrImportPagesInvalid):
		return http.StatusBadRequest, apierr.CodeSiteImportPagesInvalid
	case errors.Is(err, sitedom.ErrImportNotFound):
		return http.StatusNotFound, apierr.CodeSiteImportNotFound
	case errors.Is(err, sitedom.ErrImportInFlight):
		return http.StatusConflict, apierr.CodeSiteImportInProgress
	case errors.Is(err, sitedom.ErrImportFailed):
		return http.StatusBadGateway, apierr.CodeSiteImportFailed
	// --- Site language errors (slice L, decision 15) ---------------------------
	case errors.Is(err, sitedom.ErrSiteLanguagesInvalid):
		return http.StatusBadRequest, apierr.CodeSiteLanguagesInvalid
	// --- Site import mode (migration 000145) -----------------------------------
	case errors.Is(err, sitedom.ErrImportModeInvalid):
		return http.StatusBadRequest, apierr.CodeSiteImportModeInvalid
	// --- Site branding, themes and favicon (migration 000144) ------------------
	case errors.Is(err, sitedom.ErrSiteBrandingInvalid):
		return http.StatusBadRequest, apierr.CodeSiteBrandingInvalid
	case errors.Is(err, sitedom.ErrSiteFaviconInvalid):
		return http.StatusBadRequest, apierr.CodeSiteFaviconInvalid
	case errors.Is(err, sitedom.ErrSiteFaviconTooLarge):
		return http.StatusBadRequest, apierr.CodeSiteFaviconTooLarge
	case errors.Is(err, sitedom.ErrSiteFaviconNotFound):
		return http.StatusNotFound, apierr.CodeSiteFaviconNotFound
	case errors.Is(err, sitedom.ErrSiteStorageUnavailable):
		return http.StatusServiceUnavailable, apierr.CodeSiteStorageUnavailable
	// --- Site fonts (the branding panel's typography section) --------------------
	case errors.Is(err, sitedom.ErrSiteFontInvalid):
		return http.StatusBadRequest, apierr.CodeSiteFontInvalid
	case errors.Is(err, sitedom.ErrSiteFontTooLarge):
		return http.StatusBadRequest, apierr.CodeSiteFontTooLarge
	case errors.Is(err, sitedom.ErrSiteFontLimit):
		return http.StatusBadRequest, apierr.CodeSiteFontLimit
	case errors.Is(err, sitedom.ErrSiteFontNotFound):
		return http.StatusNotFound, apierr.CodeSiteFontNotFound
	case errors.Is(err, sitedom.ErrSiteFontSearchFailed):
		return http.StatusBadGateway, apierr.CodeSiteFontSearchFailed
	// --- Site AI documents (migration 000146) ----------------------------------
	case errors.Is(err, sitedom.ErrSiteAIDocumentInvalid):
		return http.StatusBadRequest, apierr.CodeSiteAIDocumentInvalid
	case errors.Is(err, sitedom.ErrSiteAIDocumentTooLarge):
		return http.StatusBadRequest, apierr.CodeSiteAIDocumentTooLarge
	case errors.Is(err, sitedom.ErrSiteAIDocumentLimitReached):
		return http.StatusConflict, apierr.CodeSiteAIDocumentLimitReached
	case errors.Is(err, sitedom.ErrSiteAIDocumentNotFound):
		return http.StatusNotFound, apierr.CodeSiteAIDocumentNotFound
	case errors.Is(err, sitedom.ErrSiteAIDocumentStoreUnavailable):
		return http.StatusServiceUnavailable, apierr.CodeSiteAIDocumentStoreUnavailable
	// --- Site named forms (migration 000152) -----------------------------------
	case errors.Is(err, sitedom.ErrSiteFormNotFound):
		return http.StatusNotFound, apierr.CodeSiteFormNotFound
	case errors.Is(err, sitedom.ErrSiteFormSlugInvalid):
		return http.StatusBadRequest, apierr.CodeSiteFormSlugInvalid
	case errors.Is(err, sitedom.ErrSiteFormInvalid):
		return http.StatusBadRequest, apierr.CodeSiteFormInvalid
	case errors.Is(err, sitedom.ErrSiteFormFieldInvalid):
		return http.StatusUnprocessableEntity, apierr.CodeSiteFormFieldInvalid
	case errors.Is(err, sitedom.ErrSiteFormSlugTaken):
		return http.StatusConflict, apierr.CodeSiteFormSlugTaken
	case errors.Is(err, sitedom.ErrSiteFormLimitReached):
		return http.StatusConflict, apierr.CodeSiteFormLimitReached
	case errors.Is(err, sitedom.ErrSiteFormMainProtected):
		return http.StatusConflict, apierr.CodeSiteFormMainProtected
	case errors.Is(err, sitedom.ErrSiteFormNoDestination):
		return http.StatusConflict, apierr.CodeSiteFormNoDestination
	case errors.Is(err, sitedom.ErrSiteFormDestinationInvalid):
		return http.StatusBadRequest, apierr.CodeSiteFormDestinationInvalid
	case errors.Is(err, sitedom.ErrSiteFormAutomationForbidden):
		return http.StatusForbidden, apierr.CodeSiteFormAutomationForbidden
	case errors.Is(err, sitedom.ErrSiteFormNodeInvalid):
		return http.StatusUnprocessableEntity, apierr.CodeSiteFormNodeInvalid
	// --- Site pages (slice 3) --------------------------------------------------
	case errors.Is(err, sitedom.ErrSitePageRouteInvalid):
		return http.StatusBadRequest, apierr.CodeSitePageRouteInvalid
	case errors.Is(err, sitedom.ErrSitePageExists):
		return http.StatusConflict, apierr.CodeSitePageExists
	case errors.Is(err, sitedom.ErrSitePageMissing):
		return http.StatusNotFound, apierr.CodeSitePageNotFound
	case errors.Is(err, sitedom.ErrSitePageInvalid):
		return http.StatusBadRequest, apierr.CodeSitePageInvalid
	case errors.Is(err, sitedom.ErrSitePageSourceNotFound):
		return http.StatusNotFound, apierr.CodeSitePageSourceNotFound
	case errors.Is(err, sitedom.ErrSitePageSourceInvalid):
		return http.StatusBadRequest, apierr.CodeSitePageSourceInvalid
	case errors.Is(err, sitedom.ErrSitePageSourceTooLarge):
		return http.StatusRequestEntityTooLarge, apierr.CodeSitePageSourceTooLarge
	case errors.Is(err, sitedom.ErrSitePageSourceKit):
		return http.StatusBadRequest, apierr.CodeSitePageSourceKit
	case errors.Is(err, sitedom.ErrSitePageHomeProtected):
		// The same posture as the site's main form: the object exists and is
		// perfectly removable in principle, this one route is simply protected.
		return http.StatusConflict, apierr.CodeSitePageHomeProtected
	// --- Automation errors -----------------------------------------------------
	case errors.Is(err, automationdom.ErrNotFound):
		return http.StatusNotFound, apierr.CodeAutomationNotFound
	case errors.Is(err, automationdom.ErrNameInvalid):
		return http.StatusBadRequest, apierr.CodeAutomationNameInvalid
	case errors.Is(err, automationdom.ErrNodeNotFound):
		return http.StatusNotFound, apierr.CodeAutomationNodeNotFound
	case errors.Is(err, automationdom.ErrNodeInvalidKind):
		return http.StatusBadRequest, apierr.CodeAutomationNodeInvalidKind
	case errors.Is(err, automationdom.ErrNodeInvalidType):
		return http.StatusBadRequest, apierr.CodeAutomationNodeInvalidType
	case errors.Is(err, automationdom.ErrNodeConfigInvalid):
		return http.StatusBadRequest, apierr.CodeAutomationNodeConfigInvalid
	case errors.Is(err, automationdom.ErrNodeCrossProject):
		return http.StatusBadRequest, apierr.CodeAutomationNodeCrossProject
	case errors.Is(err, automationdom.ErrEdgeNotFound):
		return http.StatusNotFound, apierr.CodeAutomationEdgeNotFound
	case errors.Is(err, automationdom.ErrRunNotFound):
		return http.StatusNotFound, apierr.CodeAutomationRunNotFound
	case errors.Is(err, automationdom.ErrEdgeSelfLoop):
		return http.StatusBadRequest, apierr.CodeAutomationEdgeSelfLoop
	case errors.Is(err, automationdom.ErrEdgeCrossAutomation):
		return http.StatusBadRequest, apierr.CodeAutomationEdgeCrossAutomation
	case errors.Is(err, automationdom.ErrEdgeCycle):
		return http.StatusBadRequest, apierr.CodeAutomationEdgeCycle
	case errors.Is(err, automationdom.ErrEdgeIntoTrigger):
		return http.StatusBadRequest, apierr.CodeAutomationEdgeIntoTrigger
	case errors.Is(err, automationdom.ErrEdgeDuplicate):
		return http.StatusConflict, apierr.CodeAutomationEdgeDuplicate
	case errors.Is(err, automationdom.ErrEdgeRequiresTargetTask):
		return http.StatusBadRequest, apierr.CodeAutomationEdgeRequiresTargetTask
	case errors.Is(err, automationdom.ErrEdgeHandleRequired):
		return http.StatusBadRequest, apierr.CodeAutomationEdgeHandleRequired
	case errors.Is(err, automationdom.ErrEdgeHandleNotAllowed):
		return http.StatusBadRequest, apierr.CodeAutomationEdgeHandleNotAllowed
	case errors.Is(err, automationdom.ErrActivateNoTrigger):
		return http.StatusBadRequest, apierr.CodeAutomationActivateNoTrigger
	case errors.Is(err, automationdom.ErrActivateNoAction):
		return http.StatusBadRequest, apierr.CodeAutomationActivateNoAction
	case errors.Is(err, automationdom.ErrWebhookTokenInvalid):
		return http.StatusUnauthorized, apierr.CodeAutomationWebhookTokenInvalid
	case errors.Is(err, automationdom.ErrUpdateTaskSelfParent):
		return http.StatusBadRequest, apierr.CodeAutomationUpdateTaskSelfParent
	case errors.Is(err, automationdom.ErrBlockDisabled):
		return http.StatusConflict, apierr.CodeAutomationBlockDisabled
	case errors.Is(err, automationdom.ErrInputInvalid):
		return http.StatusBadRequest, apierr.CodeAutomationInputInvalid
	case errors.Is(err, automationdom.ErrAutomationInactive):
		return http.StatusConflict, apierr.CodeAutomationInactive
	case errors.Is(err, automationdom.ErrNoAPITrigger):
		return http.StatusBadRequest, apierr.CodeAutomationNoAPITrigger
	case errors.Is(err, automationdom.ErrAmbiguousAPITrigger):
		return http.StatusBadRequest, apierr.CodeAutomationAmbiguousAPITrigger
	// --- Document automation (docauto) errors ------------------------------
	case errors.Is(err, docautodom.ErrFormNotFound):
		return http.StatusNotFound, apierr.CodeDocautoFormNotFound
	case errors.Is(err, docautodom.ErrDocumentNotFound):
		return http.StatusNotFound, apierr.CodeDocautoDocumentNotFound
	case errors.Is(err, docautodom.ErrInvalidInput):
		return http.StatusBadRequest, apierr.CodeDocautoInvalidInput
	case errors.Is(err, docautodom.ErrFormNameTaken):
		return http.StatusConflict, apierr.CodeDocautoFormNameTaken
	case errors.Is(err, docautodom.ErrTemplateMissing):
		return http.StatusConflict, apierr.CodeDocautoTemplateMissing
	case errors.Is(err, docautodom.ErrNotPublished):
		return http.StatusConflict, apierr.CodeDocautoNotPublished
	case errors.Is(err, docautodom.ErrNoSourceFile):
		return http.StatusUnprocessableEntity, apierr.CodeDocautoNoSourceFile
	case errors.Is(err, docautodom.ErrBlockingIssues):
		return http.StatusConflict, apierr.CodeDocautoBlockingIssues
	case errors.Is(err, docautodom.ErrOverrideReasonRequired):
		return http.StatusUnprocessableEntity, apierr.CodeDocautoOverrideReasonRequired
	case errors.Is(err, docautodom.ErrProviderNotConfigured):
		return http.StatusConflict, apierr.CodeDocautoProviderNotConfigured
	case errors.Is(err, docautodom.ErrProviderFailed):
		return http.StatusBadGateway, apierr.CodeDocautoProviderFailed
	case errors.Is(err, docautodom.ErrNotFilled):
		return http.StatusConflict, apierr.CodeDocautoNotFilled
	case errors.Is(err, docautodom.ErrMarkupStale):
		return http.StatusConflict, apierr.CodeDocautoMarkupStale
	case errors.Is(err, docautodom.ErrTemplateNotMarked):
		return http.StatusUnprocessableEntity, apierr.CodeDocautoTemplateNotMarked
	case errors.Is(err, annotationdom.ErrAnnotationNotFound):
		return http.StatusNotFound, apierr.CodeAnnotationNotFound
	case errors.Is(err, annotationdom.ErrAnnotationBodyEmpty),
		errors.Is(err, annotationdom.ErrCommentBodyEmpty):
		return http.StatusBadRequest, apierr.CodeAnnotationBodyEmpty
	case errors.Is(err, annotationdom.ErrAnnotationAlreadyHasTask):
		return http.StatusConflict, apierr.CodeAnnotationAlreadyHasTask
	case errors.Is(err, annotationdom.ErrAnnotationTaskCreationInProgress):
		return http.StatusConflict, apierr.CodeAnnotationTaskCreationInProgress
	case errors.Is(err, annotationdom.ErrAnnotationScreenshotNotUploaded):
		return http.StatusNotFound, apierr.CodeAnnotationScreenshotNotUploaded
	case errors.Is(err, annotationdom.ErrAnnotationScreenshotMismatch):
		return http.StatusNotFound, apierr.CodeAnnotationScreenshotMismatch
	case errors.Is(err, annotationdom.ErrPortForwardNotFound):
		return http.StatusNotFound, apierr.CodePortForwardNotFound
	// --- Knowledge base errors (phase 4, tasks 4.4/4.5) ---------------------------
	case errors.Is(err, knowledgedom.ErrNotFound):
		return http.StatusNotFound, apierr.CodeKnowledgeNotFound
	case errors.Is(err, knowledgedom.ErrNameTaken):
		return http.StatusConflict, apierr.CodeKnowledgeNameTaken
	case errors.Is(err, knowledgedom.ErrDuplicateDocument):
		return http.StatusConflict, apierr.CodeKnowledgeDocumentDuplicate
	case errors.Is(err, knowledgedom.ErrDisabled):
		return http.StatusServiceUnavailable, apierr.CodeKnowledgeDisabled
	case errors.Is(err, knowledgedom.ErrSourceUnreachable):
		// The caller's request was well-formed; the far end failed. 502 keeps
		// that distinction visible to the UI, which offers "try again" rather
		// than "fix the link".
		return http.StatusBadGateway, apierr.CodeKnowledgeSourceUnreachable
	case errors.Is(err, knowledgedom.ErrSourceTooLarge):
		return http.StatusRequestEntityTooLarge, apierr.CodeKnowledgeSourceTooLarge
	case knowledgedom.IsValidationError(err):
		return http.StatusBadRequest, apierr.CodeBadRequest
	// --- SQL data connectors (phase 5, task 5.1) --------------------------
	case errors.Is(err, sqlconndom.ErrNotFound):
		return http.StatusNotFound, apierr.CodeSQLConnectionNotFound
	case errors.Is(err, sqlconndom.ErrNameTaken):
		return http.StatusConflict, apierr.CodeSQLConnectionNameTaken
	case errors.Is(err, sqlconndom.ErrUnknownConnection):
		return http.StatusBadRequest, apierr.CodeSQLUnknownConnection
	case errors.Is(err, sqlconndom.ErrPasswordUnreadable):
		// The admin's request is well-formed but cannot be served with the
		// stored ciphertext; the form asks for the password again.
		return http.StatusConflict, apierr.CodeSQLConnectionPasswordUnreadable
	case sqlconndom.IsValidationError(err):
		return http.StatusBadRequest, apierr.CodeSQLConnectionInvalid
	// --- SQL data connectors, agent tools (phase 5, task 5.2) --------------
	case errors.Is(err, sqlconndom.ErrNotBound):
		// An unbound connection is answered as if it did not exist: an agent
		// has no business learning which connections the workspace holds.
		return http.StatusNotFound, apierr.CodeSQLConnectionNotFound
	case errors.Is(err, sqlconndom.ErrQueryRejected):
		// The guard's explanation travels in the message — the agent needs
		// to know which word to remove.
		return http.StatusBadRequest, apierr.CodeSQLQueryRejected
	case errors.Is(err, sqlconndom.ErrQueryFailed):
		return http.StatusBadRequest, apierr.CodeSQLQueryFailed
	case errors.Is(err, sqlconndom.ErrTableRequired):
		return http.StatusBadRequest, apierr.CodeBadRequest
	// --- 1C data connectors (phase 5, tasks 5.4/5.5) -----------------------
	case errors.Is(err, onecdom.ErrNotFound):
		return http.StatusNotFound, apierr.CodeOnecConnectionNotFound
	case errors.Is(err, onecdom.ErrNotBound):
		// An unbound publication is answered as if it did not exist: an agent
		// has no business learning which publications the workspace holds.
		return http.StatusNotFound, apierr.CodeOnecConnectionNotFound
	case errors.Is(err, onecdom.ErrNameTaken):
		return http.StatusConflict, apierr.CodeOnecConnectionNameTaken
	case errors.Is(err, onecdom.ErrUnknownConnection):
		return http.StatusBadRequest, apierr.CodeOnecUnknownConnection
	case errors.Is(err, onecdom.ErrPasswordUnreadable):
		// The admin's request is well-formed but cannot be served with the
		// stored ciphertext; the form asks for the password again.
		return http.StatusConflict, apierr.CodeOnecConnectionPasswordUnreadable
	case onecdom.IsValidationError(err):
		return http.StatusBadRequest, apierr.CodeOnecConnectionInvalid
	case errors.Is(err, onecdom.ErrEntityUnknown):
		return http.StatusBadRequest, apierr.CodeOnecEntityUnknown
	case errors.Is(err, onecdom.ErrMetadataUnreadable):
		// The publication answered with something this build cannot parse;
		// the admin needs the message, not a generic 500.
		return http.StatusBadRequest, apierr.CodeOnecRequestFailed
	case errors.Is(err, onecdom.ErrRequestFailed):
		return http.StatusBadGateway, apierr.CodeOnecRequestFailed
	// --- Cloud-drive connector (drive feature, slice A) --------------------
	case errors.Is(err, drivedom.ErrNotFound):
		return http.StatusNotFound, apierr.CodeDriveConnectionNotFound
	case errors.Is(err, drivedom.ErrAccountNotOwned):
		// Another member's personal account is not this caller's to use,
		// but its existence is not a secret either: the node panel has to
		// explain why the node it referenced stopped working.
		return http.StatusForbidden, apierr.CodeDriveAccountNotOwned
	case errors.Is(err, drivedom.ErrNameTaken):
		return http.StatusConflict, apierr.CodeDriveConnectionNameTaken
	case errors.Is(err, drivedom.ErrCredentialUnreadable):
		return http.StatusConflict, apierr.CodeDriveCredentialUnreadable
	case errors.Is(err, drivedom.ErrAccessRevoked):
		return http.StatusConflict, apierr.CodeDriveAccessRevoked
	case errors.Is(err, drivedom.ErrFolderNotFound):
		return http.StatusNotFound, apierr.CodeDriveFolderNotFound
	case errors.Is(err, drivedom.ErrOAuthNotConfigured):
		return http.StatusConflict, apierr.CodeDriveOAuthNotConfigured
	case errors.Is(err, drivedom.ErrOAuthStateInvalid):
		return http.StatusBadRequest, apierr.CodeDriveOAuthStateInvalid
	case errors.Is(err, drivedom.ErrNodePaused):
		return http.StatusConflict, apierr.CodeDriveNodePaused
	case drivedom.IsValidationError(err):
		return http.StatusBadRequest, apierr.CodeDriveConnectionInvalid
	// --- HTTP secret values and the outbound-call journal -----------------
	case errors.Is(err, httpsecretdom.ErrValueInConfig):
		// Ordered before IsValidationError, which also matches this sentinel:
		// the builder needs its own code to offer "перенести в секрет" rather
		// than a generic invalid-config notice.
		return http.StatusBadRequest, apierr.CodeAutomationCredentialInConfig
	case errors.Is(err, httpsecretdom.ErrNotFound):
		// Also the answer a node gets when the secret it references was
		// deleted: the reason is in the run step, not in the status code.
		return http.StatusNotFound, apierr.CodeHTTPSecretNotFound
	case errors.Is(err, httpsecretdom.ErrNameTaken):
		return http.StatusConflict, apierr.CodeHTTPSecretNameTaken
	case errors.Is(err, httpsecretdom.ErrValueUnreadable):
		return http.StatusConflict, apierr.CodeHTTPSecretValueUnreadable
	case errors.Is(err, automationdom.ErrAPICallNotFound):
		return http.StatusNotFound, apierr.CodeAPICallNotFound
	case errors.Is(err, automationdom.ErrAPICallResetRefused):
		// The row says the call went out; resetting it would send it again.
		return http.StatusConflict, apierr.CodeAPICallResetRefused
	case httpsecretdom.IsValidationError(err):
		return http.StatusBadRequest, apierr.CodeHTTPSecretInvalid
	// --- Project mail: team mailboxes (mail service desk, slice 1) ------------
	//
	// Three of these share 409 for a reason: the row is stored correctly and simply
	// cannot be used until a person acts — re-entering a password, reconnecting a
	// mailbox, switching SMTP AUTH back on in the tenant. Only the code tells them
	// apart, which is why MAIL_AUTH_FAILED, MAIL_ENCRYPTION_REQUIRED and
	// MAIL_SEND_REFUSED are not one code with one sentence.
	case errors.Is(err, maildom.ErrMailboxNotFound):
		return http.StatusNotFound, apierr.CodeMailboxNotFound
	case errors.Is(err, maildom.ErrThreadNotFound):
		return http.StatusNotFound, apierr.CodeMailThreadNotFound
	case errors.Is(err, maildom.ErrMessageNotFound):
		return http.StatusNotFound, apierr.CodeMailMessageNotFound
	case errors.Is(err, maildom.ErrNotFound):
		// Ordered after the kinded ones, which unwrap to this: a row mail cannot name —
		// a ledger entry, one part of a letter.
		return http.StatusNotFound, apierr.CodeMailNotFound
	case errors.Is(err, maildom.ErrEmailTaken):
		return http.StatusConflict, apierr.CodeMailAddressTaken
	case errors.Is(err, maildom.ErrCredentialUnreadable):
		// The local key changed, not the provider's opinion of the credential.
		return http.StatusConflict, apierr.CodeMailEncryptionRequired
	case errors.Is(err, maildom.ErrCredentialRejected):
		return http.StatusConflict, apierr.CodeMailAuthFailed
	case errors.Is(err, maildom.ErrMailboxRevoked):
		return http.StatusConflict, apierr.CodeMailboxRevoked
	case errors.Is(err, maildom.ErrBodyUnavailable):
		// The headers are stored and true; only the text is out of reach.
		return http.StatusConflict, apierr.CodeMailBodyUnavailable
	case errors.Is(err, maildom.ErrOAuthNotConfigured):
		return http.StatusConflict, apierr.CodeMailOAuthNotConfigured
	case errors.Is(err, maildom.ErrOAuthStateInvalid):
		return http.StatusBadRequest, apierr.CodeMailOAuthStateInvalid
	case errors.Is(err, maildom.ErrMessageDuplicate):
		// The letter is there under another UID, so nothing is missing and nothing is
		// to store twice: the caller's write is the row that already exists.
		return http.StatusConflict, apierr.CodeMailDuplicateMessage
	case errors.Is(err, maildom.ErrSendRefused):
		return http.StatusConflict, apierr.CodeMailSendRefused
	case errors.Is(err, maildom.ErrTaskCreationInProgress):
		// The task may already exist with only its link unwritten, which is the exact
		// moment a retry must not create a second one. 409 because the screen's move is
		// to wait and reread, not to send the click again.
		return http.StatusConflict, apierr.CodeMailTaskInProgress
	case errors.Is(err, maildom.ErrSendFailed):
		return http.StatusBadGateway, apierr.CodeMailSendFailed
	case errors.Is(err, maildom.ErrProviderUnavailable):
		// A dependency that is not answering, which is neither the caller's mistake nor
		// the administrator's: the next pass may simply work.
		return http.StatusServiceUnavailable, apierr.CodeMailUnreachable
	case errors.Is(err, maildom.ErrStatusInvalid), errors.Is(err, maildom.ErrNotSendable),
		errors.Is(err, maildom.ErrTriageTransitionInvalid), errors.Is(err, maildom.ErrReasonInvalid):
		// The row's own state refuses the operation, which the form can fix by asking
		// for something else.
		return http.StatusBadRequest, apierr.CodeMailStatusInvalid
	case maildom.IsValidationError(err):
		return http.StatusBadRequest, apierr.CodeMailInvalid
	default:
		return http.StatusInternalServerError, apierr.CodeInternalError
	}
}

// httpStatusForCode maps an apierr.Code to its conventional HTTP status code.
func httpStatusForCode(code apierr.Code) int {
	switch code {
	case apierr.CodeInvalidCredentials,
		apierr.CodeMissingToken,
		apierr.CodeTokenInvalid,
		apierr.CodeUnauthenticated:
		return http.StatusUnauthorized
	case apierr.CodeUserNotFound, apierr.CodeSSOProviderNotFound, apierr.CodeServiceAccountNotFound:
		return http.StatusNotFound
	case apierr.CodeSSOProviderSlugTaken:
		return http.StatusConflict
	case apierr.CodeSSOProviderInvalid, apierr.CodeSSODiscoveryFailed:
		return http.StatusBadRequest
	case apierr.CodeUsernameTaken,
		apierr.CodeEmailTaken,
		apierr.CodeAgentConversationBusy,
		apierr.CodeAgentParallelismLimitReached,
		apierr.CodeAgentEnvironmentFolderBusy:
		return http.StatusConflict
	case apierr.CodeForbidden:
		return http.StatusForbidden
	case apierr.CodeRoleNotFound:
		return http.StatusNotFound
	case apierr.CodeRoleNameTaken, apierr.CodeRoleIsSystem, apierr.CodeRoleIsDefault, apierr.CodeRoleLastAdmin,
		apierr.CodeRoleNoDefault:
		return http.StatusConflict
	case apierr.CodeRoleNameInvalid, apierr.CodeRoleRequired:
		return http.StatusBadRequest
	case apierr.CodeRolePolicyInvalid, apierr.CodeRoleNotAttachable:
		return http.StatusUnprocessableEntity
	case apierr.CodeProjectNotFound:
		return http.StatusNotFound
	case apierr.CodeProjectNameTaken, apierr.CodeProjectPrefixTaken:
		return http.StatusConflict
	case apierr.CodeProjectNameInvalid,
		apierr.CodeProjectPrefixInvalid,
		apierr.CodeProjectSectionsInvalid,
		apierr.CodeProjectTypeInvalid,
		apierr.CodeProjectCrossAccessInvalid:
		return http.StatusBadRequest
	case apierr.CodeProjectCrossAccessNotFound:
		return http.StatusNotFound
	case apierr.CodeProjectMemberNotFound:
		return http.StatusNotFound
	case apierr.CodeProjectMemberAlreadyAdded,
		apierr.CodeProjectAgentNotInvitable:
		return http.StatusConflict
	case apierr.CodeProjectMembershipRequired:
		return http.StatusForbidden
	// The sites module being switched off is a refusal rather than a missing
	// permission: the caller may hold sites:write and still be told to wait, so
	// the screen shows it as "the section is off" instead of "you lack rights".
	case apierr.CodeSiteModuleDisabled:
		return http.StatusForbidden
	// Reaching past the allow-list is the same shape of refusal: the caller may
	// hold every permission and still be told the project cannot write there.
	case apierr.CodeCrossProjectAccessDenied:
		return http.StatusForbidden
	case apierr.CodeTaskNotFound,
		apierr.CodeTaskTypeNotFound,
		apierr.CodeTaskStatusNotFound,
		apierr.CodeSprintNotFound,
		apierr.CodeTaskLinkNotFound,
		apierr.CodeViewNotFound,
		apierr.CodeCustomFieldNotFound,
		apierr.CodeFileNotFound,
		apierr.CodeAttachmentNotFound:
		return http.StatusNotFound
	// Conversation upload limits (migration 000119). A refused extension is not
	// a malformed request, and a per-turn quota is a size problem rather than a
	// permission one; the composer branches on each of the three statuses.
	case apierr.CodeAttachmentTypeBlocked:
		return http.StatusUnsupportedMediaType
	case apierr.CodeAttachmentTooLarge, apierr.CodeAttachmentQuotaExceeded:
		return http.StatusRequestEntityTooLarge
	case apierr.CodeAttachmentNotAuthor:
		return http.StatusForbidden
	case apierr.CodeUploadNotPending,
		apierr.CodeAttachmentInvalid,
		apierr.CodeMultipartUploadIDRequired,
		apierr.CodeNotMultipartUpload,
		apierr.CodeUploadIDMismatch,
		apierr.CodeMultipartPartsEmpty,
		apierr.CodeTaskTitleInvalid,
		apierr.CodeEpicCannotHaveParent,
		apierr.CodeTaskCannotBeOwnParent,
		apierr.CodeTaskParentCycleDetected,
		apierr.CodeTaskParentNotInProject,
		apierr.CodeTaskRefNotInProject,
		apierr.CodeTaskLinkSelf,
		apierr.CodeTaskLinkCrossProject,
		apierr.CodeTaskTypeNameInvalid,
		apierr.CodeTaskStatusNameInvalid,
		apierr.CodeTaskStatusCategoryInvalid,
		apierr.CodeTaskStatusReorderInvalid,
		apierr.CodeSprintNameInvalid,
		apierr.CodeSprintStatusInvalid,
		apierr.CodeViewNameInvalid,
		apierr.CodeViewTypeInvalid,
		apierr.CodeViewReorderInvalid,
		apierr.CodeViewPluginConfigRequired,
		apierr.CodeCustomFieldKeyInvalid,
		apierr.CodeCustomFieldTypeInvalid,
		apierr.CodeCustomFieldNameInvalid,
		apierr.CodeActivityNotAComment,
		apierr.CodeCommentContentInvalid,
		apierr.CodeCommentActorUnidentified:
		return http.StatusBadRequest
	case apierr.CodeActivityNotFound:
		return http.StatusNotFound
	case apierr.CodeActivityForbidden:
		return http.StatusForbidden
	case apierr.CodeViewIsLastView,
		apierr.CodeSprintAlreadyComplete,
		apierr.CodeTaskLinkDuplicate,
		apierr.CodeCustomFieldKeyTaken,
		apierr.CodeTaskTypeNameReserved,
		apierr.CodeTaskStatusInUseByAutomation:
		return http.StatusConflict
	case apierr.CodeTaskTypeIsSystem:
		return http.StatusForbidden
	case apierr.CodeDocNotFound,
		apierr.CodeDocFolderNotFound,
		apierr.CodeDocSnapshotNotFound,
		apierr.CodeDocActivityNotFound:
		return http.StatusNotFound
	case apierr.CodeDocTitleInvalid,
		apierr.CodeDocNoteInvalid,
		apierr.CodeDocFolderNameInvalid,
		apierr.CodeDocFolderNotInProject,
		apierr.CodeDocFolderSelfParent,
		apierr.CodeDocFolderCycle,
		apierr.CodeDocActivityNotAComment,
		apierr.CodeDocCommentContentInvalid,
		apierr.CodeDocCommentActorUnidentified:
		return http.StatusBadRequest
	case apierr.CodeDocActivityForbidden:
		return http.StatusForbidden
	case apierr.CodeNotificationNotFound:
		return http.StatusNotFound
	case apierr.CodeGitHubIntegrationNotFound,
		apierr.CodeGitHubRepositoryNotFound,
		apierr.CodeGitHubPRNotFound,
		apierr.CodeGitHubPRLinkNotFound:
		return http.StatusNotFound
	case apierr.CodeGitHubPRAlreadyLinked,
		apierr.CodeGitHubBranchAlreadyLinked:
		return http.StatusConflict
	case apierr.CodeGitHubInvalidToken:
		return http.StatusUnprocessableEntity
	case apierr.CodeGitHubWebhookURLRequired:
		return http.StatusInternalServerError
	case apierr.CodeGitHubRepoNotAccessible:
		return http.StatusNotFound
	case apierr.CodeGitHubRepoAlreadyLinked:
		return http.StatusConflict
	case apierr.CodeGitHubWebhookCreationFailed:
		return http.StatusBadRequest
	case apierr.CodeGitHubWebhookURLNotPublic:
		return http.StatusUnprocessableEntity
	case apierr.CodeGitHubTokenInsufficientPermissions:
		return http.StatusForbidden
	case apierr.CodeAPIKeyNotFound:
		return http.StatusNotFound
	case apierr.CodeAPIKeyRevoked, apierr.CodeAPIKeyExpired:
		return http.StatusUnauthorized
	case apierr.CodeAPIKeyNameInvalid, apierr.CodeAPIKeyNameTooLong:
		return http.StatusBadRequest
	case apierr.CodePluginNotFound:
		return http.StatusNotFound
	case apierr.CodePluginNameTaken,
		apierr.CodePluginAlreadyUpToDate,
		apierr.CodePluginDowngradeNotAllowed,
		apierr.CodePluginIncompatibleHostVersion:
		return http.StatusConflict
	case apierr.CodePayloadTooLarge, apierr.CodeSkillPackageTooLarge, apierr.CodeKnowledgeFileTooLarge:
		return http.StatusRequestEntityTooLarge
	case apierr.CodeKnowledgeNotFound:
		return http.StatusNotFound
	case apierr.CodeKnowledgeNameTaken, apierr.CodeKnowledgeDocumentDuplicate:
		return http.StatusConflict
	case apierr.CodeKnowledgeDisabled:
		return http.StatusServiceUnavailable
	case apierr.CodeKnowledgeFileUnsupported:
		return http.StatusUnsupportedMediaType
	case apierr.CodePreviewUnsupported:
		return http.StatusUnsupportedMediaType
	case apierr.CodePreviewUnavailable:
		return http.StatusServiceUnavailable
	case apierr.CodeImageGenNotConfigured:
		return http.StatusConflict
	case apierr.CodeImageGenFailed:
		return http.StatusBadGateway
	case apierr.CodeImageGenPromptInvalid, apierr.CodeImageGenInvalidSettings:
		return http.StatusBadRequest
	// An unconfigured provider is 503 rather than 400: the agent's call was
	// well-formed, and the deployment is the part that is missing something.
	case apierr.CodeWebSearchNotConfigured:
		return http.StatusServiceUnavailable
	case apierr.CodeWebSearchDisabled:
		return http.StatusForbidden
	case apierr.CodeWebSearchBlocked, apierr.CodeWebSearchFailed:
		return http.StatusBadGateway
	case apierr.CodeWebSearchRateLimited:
		return http.StatusTooManyRequests
	case apierr.CodeWebSearchInvalidSettings:
		return http.StatusBadRequest
	case apierr.CodeKnowledgeFileEmpty:
		return http.StatusUnprocessableEntity
	case apierr.CodeAgentNotFound,
		apierr.CodeAgentTypeNotFound,
		apierr.CodeAgentMCPServerNotFound,
		apierr.CodeAgentSkillNotFound,
		apierr.CodeAgentConversationNotFound,
		apierr.CodeAgentChatSessionNotFound,
		apierr.CodeSkillPackageNotFound,
		apierr.CodeAgentEnvVarNotFound:
		return http.StatusNotFound
	case apierr.CodeAgentHandleTaken,
		apierr.CodeAgentConversationNotRunning,
		apierr.CodeAgentConversationAlreadyStopped,
		apierr.CodeAgentSkillAlreadyAttached,
		apierr.CodeSkillPackageInUse,
		apierr.CodeAgentEnvVarKeyTaken:
		return http.StatusConflict
	case apierr.CodeAgentHandleInvalid,
		apierr.CodeAgentNameInvalid,
		apierr.CodeAgentTypeInvalid,
		apierr.CodeAgentACPProviderInvalid,
		apierr.CodeAgentACPCommandRequired,
		apierr.CodeAgentACPModelInvalid,
		apierr.CodeAgentFieldNotSupportedForType,
		apierr.CodeAgentChatLLMRequired,
		apierr.CodeAgentEnvVarKeyInvalid,
		apierr.CodeAgentEnvVarKeyReserved,
		apierr.CodeAgentSkillNameReserved,
		apierr.CodeAgentSkillNameInvalid,
		apierr.CodeSkillPackageManifestInvalid,
		apierr.CodeSkillPackageManifestMissing,
		apierr.CodeSkillPackageSourceUnsupported,
		apierr.CodeSkillPackageFetchFailed,
		apierr.CodeSkillPackageNameReserved,
		apierr.CodeSkillPackageEmpty,
		apierr.CodeAgentNotSupportedForACPAgent,
		apierr.CodeAgentConversationInvalidCursor,
		apierr.CodeAgentDefaultEnvironmentInvalid,
		apierr.CodeAgentDefaultFolderInvalid,
		apierr.CodeAgentParallelismLimitUnsupported,
		apierr.CodeAgentOnBusyInvalid,
		apierr.CodeAgentCLIProviderInvalid,
		apierr.CodeAgentCLIAuthModeInvalid,
		apierr.CodeAgentCLIProviderNoAPIKeyAuth,
		apierr.CodeAgentDefaultEnvironmentRequiredForCLIProvider,
		apierr.CodeAgentCLIProviderNotSupportedForGlobalAgents,
		apierr.CodeAgentNotProviderCLI,
		apierr.CodeAgentRagModeInvalid:
		return http.StatusBadRequest
	case apierr.CodeProjectExportNotFound:
		return http.StatusNotFound
	case apierr.CodeProjectExportInProgress,
		apierr.CodeProjectExportNotReady:
		return http.StatusConflict
	case apierr.CodeProjectExportExpired:
		return http.StatusGone
	case apierr.CodeGitNotFound:
		return http.StatusNotFound
	case apierr.CodeGitAlreadyLinked, apierr.CodeGitNoIdentity, apierr.CodeGitIdentityExists, apierr.CodeGitAccessNotGranted, apierr.CodeGitRepositoryNotVisible:
		return http.StatusConflict
	case apierr.CodeGitSetupInvalid:
		return http.StatusBadRequest
	case apierr.CodeGitPublicURLRequired:
		return http.StatusUnprocessableEntity
	case apierr.CodeGitProviderUnavailable:
		return http.StatusServiceUnavailable
	case apierr.CodeGitProviderRejected:
		return http.StatusUnprocessableEntity
	case apierr.CodeEnvironmentNotFound,
		apierr.CodeEnvironmentFolderNotFound,
		apierr.CodeEnvironmentSSHKeyNotFound,
		apierr.CodeEnvironmentPortForwardNotFound:
		return http.StatusNotFound
	case apierr.CodeEnvironmentSlugTaken,
		apierr.CodeEnvironmentBusy,
		apierr.CodeEnvironmentNotRunning,
		apierr.CodeEnvironmentFolderPathTaken,
		apierr.CodeEnvironmentSSHKeyFingerprintTaken,
		apierr.CodeEnvironmentPortForwardContainerPortTaken:
		return http.StatusConflict
	case apierr.CodeEnvironmentNameInvalid,
		apierr.CodeEnvironmentFolderPathInvalid,
		apierr.CodeEnvironmentSSHKeyInvalid,
		apierr.CodeEnvironmentPortForwardContainerPortInvalid,
		apierr.CodeEnvironmentCPULimitInvalid,
		apierr.CodeEnvironmentMemoryLimitInvalid:
		return http.StatusBadRequest
	case apierr.CodeAutomationNotFound,
		apierr.CodeAutomationNodeNotFound,
		apierr.CodeAutomationEdgeNotFound:
		return http.StatusNotFound
	case apierr.CodeAutomationEdgeDuplicate, apierr.CodeAutomationBlockDisabled:
		return http.StatusConflict
	case apierr.CodeAutomationNameInvalid,
		apierr.CodeAutomationNodeInvalidKind,
		apierr.CodeAutomationNodeInvalidType,
		apierr.CodeAutomationNodeConfigInvalid,
		apierr.CodeAutomationNodeCrossProject,
		apierr.CodeAutomationEdgeSelfLoop,
		apierr.CodeAutomationEdgeCrossAutomation,
		apierr.CodeAutomationEdgeCycle,
		apierr.CodeAutomationEdgeIntoTrigger,
		apierr.CodeAutomationEdgeHandleRequired,
		apierr.CodeAutomationEdgeHandleNotAllowed,
		apierr.CodeAutomationActivateNoTrigger,
		apierr.CodeAutomationActivateNoAction:
		return http.StatusBadRequest
	case apierr.CodeDocautoFormNotFound, apierr.CodeDocautoDocumentNotFound:
		return http.StatusNotFound
	case apierr.CodeDocautoFormNameTaken, apierr.CodeDocautoTemplateMissing,
		apierr.CodeDocautoNotPublished, apierr.CodeDocautoBlockingIssues,
		apierr.CodeDocautoProviderNotConfigured, apierr.CodeDocautoNotFilled:
		return http.StatusConflict
	case apierr.CodeDocautoInvalidInput:
		return http.StatusBadRequest
	case apierr.CodeDocautoNoSourceFile, apierr.CodeDocautoOverrideReasonRequired:
		return http.StatusUnprocessableEntity
	case apierr.CodeDocautoProviderFailed:
		return http.StatusBadGateway
	case apierr.CodeAnnotationNotFound,
		apierr.CodeAnnotationScreenshotNotUploaded,
		apierr.CodeAnnotationScreenshotMismatch,
		apierr.CodePortForwardNotFound:
		return http.StatusNotFound
	case apierr.CodeAnnotationBodyEmpty:
		return http.StatusBadRequest
	case apierr.CodeAnnotationAlreadyHasTask:
		return http.StatusConflict
	case apierr.CodeMeetingNotFound, apierr.CodeMeetingInviteNotFound, apierr.CodeMeetingInviteInvalid:
		return http.StatusNotFound
	case apierr.CodeMeetingNotLive, apierr.CodeMeetingProtocolNotReady, apierr.CodeMeetingRecordingNotActive, apierr.CodeMeetingInviteExhausted,
		apierr.CodeMeetingProtocolBusy, apierr.CodeMeetingProtocolTemplateNameTaken, apierr.CodeMeetingProviderNotConfigured,
		apierr.CodeMeetingNoParticipant:
		return http.StatusConflict
	case apierr.CodeMeetingProtocolTemplateNotFound:
		return http.StatusNotFound
	case apierr.CodeMeetingEnded:
		return http.StatusGone
	case apierr.CodeMeetingOrganizerRequired:
		return http.StatusForbidden
	case apierr.CodeMeetingInvalid, apierr.CodeMeetingSourceTaskInvalid:
		return http.StatusBadRequest
	case apierr.CodeMeetingsDisabled:
		return http.StatusServiceUnavailable
	case apierr.CodeDriveConnectionNotFound, apierr.CodeDriveFolderNotFound:
		return http.StatusNotFound
	case apierr.CodeDriveAccountNotOwned:
		return http.StatusForbidden
	case apierr.CodeDriveConnectionNameTaken,
		apierr.CodeDriveCredentialUnreadable,
		apierr.CodeDriveAccessRevoked,
		apierr.CodeDriveOAuthNotConfigured,
		apierr.CodeDriveNodePaused:
		return http.StatusConflict
	case apierr.CodeDriveConnectionInvalid, apierr.CodeDriveOAuthStateInvalid:
		return http.StatusBadRequest
	case apierr.CodeHTTPSecretNotFound, apierr.CodeAPICallNotFound:
		return http.StatusNotFound
	case apierr.CodeHTTPSecretNameTaken, apierr.CodeHTTPSecretValueUnreadable,
		apierr.CodeAPICallResetRefused:
		return http.StatusConflict
	case apierr.CodeHTTPSecretInvalid, apierr.CodeAutomationCredentialInConfig:
		return http.StatusBadRequest
	case apierr.CodeMailboxNotFound, apierr.CodeMailThreadNotFound,
		apierr.CodeMailMessageNotFound, apierr.CodeMailNotFound:
		return http.StatusNotFound
	case apierr.CodeMailAddressTaken, apierr.CodeMailAuthFailed, apierr.CodeMailSendRefused,
		apierr.CodeMailBodyUnavailable, apierr.CodeMailEncryptionRequired, apierr.CodeMailboxRevoked,
		apierr.CodeMailOAuthNotConfigured, apierr.CodeMailDuplicateMessage, apierr.CodeMailTaskInProgress:
		return http.StatusConflict
	case apierr.CodeMailOAuthStateInvalid, apierr.CodeMailStatusInvalid, apierr.CodeMailInvalid:
		return http.StatusBadRequest
	case apierr.CodeMailSendFailed:
		return http.StatusBadGateway
	case apierr.CodeMailUnreachable:
		return http.StatusServiceUnavailable
	case apierr.CodeFeedbackInvalidSettings, apierr.CodeFeedbackReportInvalid:
		return http.StatusBadRequest
	case apierr.CodeFeedbackRateLimited:
		return http.StatusTooManyRequests
	case apierr.CodeFeedbackNotConfigured:
		return http.StatusServiceUnavailable
	case apierr.CodeBadRequest:
		return http.StatusBadRequest
	case apierr.CodeTooManyRequests:
		return http.StatusTooManyRequests
	case apierr.CodePasswordChangeRequired:
		return http.StatusForbidden
	case apierr.CodeInvalidCurrentPassword:
		return http.StatusUnprocessableEntity
	case apierr.CodeInternalError:
		return http.StatusInternalServerError
	default:
		return http.StatusInternalServerError
	}
}
