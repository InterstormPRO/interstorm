// Package apierr defines machine-readable error codes used in API error
// responses. Clients should switch on Code values rather than HTTP status
// codes or human-readable messages, because messages are subject to change.
package apierr

// Code is a stable, machine-readable string that identifies a specific error
// condition. Codes are grouped by domain prefix (e.g. AUTH_, USER_).
type Code string

const (
	// CodeInvalidCredentials represents invalid authentication credentials.
	CodeInvalidCredentials Code = "AUTH_INVALID_CREDENTIALS"
	// CodeMissingToken represents a missing authentication token.
	CodeMissingToken Code = "AUTH_MISSING_TOKEN"
	// CodeTokenInvalid represents an invalid authentication token.
	CodeTokenInvalid Code = "AUTH_TOKEN_INVALID"
	// CodeUnauthenticated represents an unauthenticated request.
	CodeUnauthenticated Code = "AUTH_UNAUTHENTICATED"

	// CodeMFARequired means the account has MFA enabled and the login carried
	// no second factor; retry with "otp" set.
	CodeMFARequired Code = "AUTH_MFA_REQUIRED"
	// CodeMFAInvalidCode means the TOTP or recovery code was wrong or reused.
	CodeMFAInvalidCode Code = "AUTH_MFA_INVALID_CODE"
	// CodeMFASetupRequired means policy requires MFA for this account and it
	// has not enrolled; it must enroll before it can sign in.
	CodeMFASetupRequired Code = "AUTH_MFA_SETUP_REQUIRED"
	// CodeIPNotAllowed means the login came from outside an IP allow-list.
	CodeIPNotAllowed Code = "AUTH_IP_NOT_ALLOWED"
	// CodeMFAAlreadyEnabled means enrollment was started on an enrolled account.
	CodeMFAAlreadyEnabled Code = "MFA_ALREADY_ENABLED"
	// CodeMFANotEnabled means the operation needs MFA to be enabled.
	CodeMFANotEnabled Code = "MFA_NOT_ENABLED"
	// CodeMFAUnavailable means the server cannot store TOTP secrets
	// (ENCRYPTION_KEY unset).
	CodeMFAUnavailable Code = "MFA_UNAVAILABLE"
	// CodePasskeyInvalid means a passkey registration did not verify.
	CodePasskeyInvalid Code = "PASSKEY_INVALID"
	// CodePasskeyLimit means the account already has the most passkeys allowed.
	CodePasskeyLimit Code = "PASSKEY_LIMIT"
	// CodePasskeyNotFound means the account has no passkey with that id.
	CodePasskeyNotFound Code = "PASSKEY_NOT_FOUND"
	// CodeInvalidCIDR means an allow-list entry is not an IP or CIDR.
	CodeInvalidCIDR Code = "INVALID_CIDR"
	// CodeSelfLockout means the saved allow-list would exclude the admin saving it.
	CodeSelfLockout Code = "SELF_LOCKOUT"
	// CodePasswordLoginDisabled means the instance is SSO-only and the account
	// is not the default super admin: it signs in through SSO, and its
	// password can be neither used nor set.
	CodePasswordLoginDisabled Code = "AUTH_PASSWORD_LOGIN_DISABLED"
	// CodeSSOOnlyNoProvider means SSO-only mode was turned on with no SSO
	// provider enabled.
	CodeSSOOnlyNoProvider Code = "SSO_ONLY_NO_PROVIDER"

	// CodeServiceAccountNotFound represents a service account that was not found.
	CodeServiceAccountNotFound Code = "SERVICE_ACCOUNT_NOT_FOUND"
	// CodeServiceAccountNameInvalid indicates a service account name is empty or too long.
	CodeServiceAccountNameInvalid Code = "SERVICE_ACCOUNT_NAME_INVALID"
	// CodeServiceAccountDescriptionTooLong indicates a service account description is too long.
	CodeServiceAccountDescriptionTooLong Code = "SERVICE_ACCOUNT_DESCRIPTION_TOO_LONG"

	// CodeUserNotFound represents a user that was not found.
	CodeUserNotFound Code = "USER_NOT_FOUND"
	// CodeUserInvalidCursor indicates a client-supplied pagination cursor failed to decode.
	CodeUserInvalidCursor Code = "USER_INVALID_CURSOR"
	// CodeUsernameTaken represents a username that is already taken.
	CodeUsernameTaken Code = "USER_USERNAME_TAKEN"
	// CodeEmailTaken represents an email that is already taken.
	CodeEmailTaken Code = "USER_EMAIL_TAKEN"
	// CodeForbidden represents a forbidden action.
	CodeForbidden Code = "FORBIDDEN"
	// CodeBadRequest represents a bad request.
	CodeBadRequest Code = "BAD_REQUEST"
	// CodeTooManyRequests indicates the client exceeded a rate limit.
	CodeTooManyRequests Code = "TOO_MANY_REQUESTS"
	// CodeInternalError represents an internal server error.
	CodeInternalError Code = "INTERNAL_ERROR"
	// CodePasswordChangeRequired indicates the user must change their password
	// before accessing any other endpoint.
	CodePasswordChangeRequired Code = "AUTH_PASSWORD_CHANGE_REQUIRED"
	// CodeInvalidCurrentPassword indicates the supplied current password is wrong.
	CodeInvalidCurrentPassword Code = "USER_INVALID_CURRENT_PASSWORD"
	// CodePasswordSetTokenInvalid indicates the password-set token is
	// unknown, expired, or already used.
	CodePasswordSetTokenInvalid Code = "USER_PASSWORD_SET_TOKEN_INVALID"

	// CodeSSOProviderNotFound indicates no (enabled) SSO provider matches.
	CodeSSOProviderNotFound Code = "SSO_PROVIDER_NOT_FOUND"
	// CodeSSOProviderSlugTaken indicates another SSO provider uses the slug.
	CodeSSOProviderSlugTaken Code = "SSO_PROVIDER_SLUG_TAKEN"
	// CodeSSOProviderInvalid indicates an invalid SSO provider configuration.
	CodeSSOProviderInvalid Code = "SSO_PROVIDER_INVALID"
	// CodeSSODiscoveryFailed indicates the issuer's OIDC discovery document
	// could not be fetched.
	CodeSSODiscoveryFailed Code = "SSO_DISCOVERY_FAILED"

	// CodeProjectNotFound indicates the requested project does not exist.
	CodeProjectNotFound Code = "PROJECT_NOT_FOUND"
	// CodeProjectNameTaken indicates the project name is already in use.
	CodeProjectNameTaken Code = "PROJECT_NAME_TAKEN"
	// CodeProjectNameInvalid indicates the project name is empty or invalid.
	CodeProjectNameInvalid Code = "PROJECT_NAME_INVALID"
	// CodeProjectPrefixTaken indicates another active project uses the prefix.
	CodeProjectPrefixTaken Code = "PROJECT_PREFIX_TAKEN"
	// CodeProjectPrefixInvalid indicates the task ID prefix is not valid.
	CodeProjectPrefixInvalid Code = "PROJECT_PREFIX_INVALID"
	// CodeProjectSectionsInvalid indicates a section-toggle update named a
	// section outside the supported set (environments, mail). The sites module
	// is not a soft toggle: it is gated by the super admin's sites_enabled flag
	// (migration 000155), so naming "sites" here is unsupported.
	CodeProjectSectionsInvalid Code = "PROJECT_SECTIONS_INVALID"
	// CodeProjectTypeInvalid indicates a project-kind update named a kind
	// outside the supported set (standard, site).
	CodeProjectTypeInvalid Code = "PROJECT_TYPE_INVALID"
	// CodeProjectCrossAccessInvalid indicates a cross-project grant the
	// allow-list cannot hold: an operation no grant names, or the project as
	// its own target.
	CodeProjectCrossAccessInvalid Code = "PROJECT_CROSS_ACCESS_INVALID"
	// CodeProjectCrossAccessNotFound indicates a revoke named a grant the
	// project does not hold.
	CodeProjectCrossAccessNotFound Code = "PROJECT_CROSS_ACCESS_NOT_FOUND"
	// CodeCrossProjectAccessDenied indicates a project of the site kind wrote in a
	// target its allow-list does not name: a lead routed to another project, an
	// automation block, or an agent's task tool. Only a super admin grants the
	// reach, so the answer is a refusal to read rather than a permission to ask for.
	CodeCrossProjectAccessDenied Code = "CROSS_PROJECT_ACCESS_DENIED"

	// CodeProjectMemberNotFound indicates the membership record was not found.
	CodeProjectMemberNotFound Code = "PROJECT_MEMBER_NOT_FOUND"
	// CodeProjectMemberAlreadyAdded indicates the user is already a member of the project.
	CodeProjectMemberAlreadyAdded Code = "PROJECT_MEMBER_ALREADY_ADDED"
	// CodeProjectAgentNotInvitable indicates only global-scope agents can be
	// invited into a project; a project-scoped agent already belongs to one.
	CodeProjectAgentNotInvitable Code = "PROJECT_AGENT_NOT_INVITABLE"
	// CodeProjectMembershipRequired means the caller holds the action's
	// permission (e.g. through a workspace-wide role) but has no active
	// project_members row, and the action needs that membership as an
	// identity: agent chat sessions, conversations and task assignees all
	// store a member id, not an account id. Unlike PROJECT_MEMBER_NOT_FOUND,
	// nothing was looked up by id — the caller is simply not a member of the
	// project it is acting in.
	CodeProjectMembershipRequired Code = "PROJECT_MEMBERSHIP_REQUIRED"

	// Meeting errors cover the opt-in project meeting lifecycle.
	CodeMeetingNotFound       Code = "MEETING_NOT_FOUND"
	CodeMeetingInviteNotFound Code = "MEETING_INVITE_NOT_FOUND"
	CodeMeetingInviteInvalid  Code = "MEETING_INVITE_INVALID"
	// CodeMeetingInviteExhausted indicates a shared guest link used up its
	// connection budget.
	CodeMeetingInviteExhausted   Code = "MEETING_INVITE_EXHAUSTED"
	CodeMeetingNotLive           Code = "MEETING_NOT_LIVE"
	CodeMeetingEnded             Code = "MEETING_ENDED"
	CodeMeetingOrganizerRequired Code = "MEETING_ORGANIZER_REQUIRED"
	CodeMeetingNoParticipant     Code = "MEETING_NO_PARTICIPANT"
	CodeMeetingInvalid           Code = "MEETING_INVALID"
	CodeMeetingProtocolNotReady  Code = "MEETING_PROTOCOL_NOT_READY"
	// CodeMeetingProtocolBusy means a generation for the same meeting is
	// already queued or running.
	CodeMeetingProtocolBusy             Code = "MEETING_PROTOCOL_BUSY"
	CodeMeetingProtocolTemplateNotFound Code = "MEETING_PROTOCOL_TEMPLATE_NOT_FOUND"
	// CodeMeetingProtocolTemplateNameTaken is a duplicate template name inside
	// one project (names are unique case-insensitively).
	CodeMeetingProtocolTemplateNameTaken Code = "MEETING_PROTOCOL_TEMPLATE_NAME_TAKEN"
	// CodeMeetingProviderNotConfigured means neither the admin settings nor the
	// environment supply a usable STT/LLM provider.
	CodeMeetingProviderNotConfigured Code = "MEETING_PROVIDER_NOT_CONFIGURED"
	CodeMeetingSourceTaskInvalid     Code = "MEETING_SOURCE_TASK_INVALID"
	CodeMeetingRecordingNotActive    Code = "MEETING_RECORDING_NOT_ACTIVE"
	CodeMeetingsDisabled             Code = "MEETINGS_DISABLED"

	// CodeTaskNotFound indicates the requested task does not exist.
	CodeTaskNotFound Code = "TASK_NOT_FOUND"
	// CodeTaskTitleInvalid indicates an empty or invalid task title.
	CodeTaskTitleInvalid Code = "TASK_TITLE_INVALID"
	// CodeEpicCannotHaveParent indicates an attempt to set a parent on an epic task.
	CodeEpicCannotHaveParent Code = "TASK_EPIC_CANNOT_HAVE_PARENT"
	// CodeTaskCannotBeOwnParent indicates an attempt to set a task as its own parent.
	CodeTaskCannotBeOwnParent Code = "TASK_CANNOT_BE_OWN_PARENT"
	// CodeTaskParentCycleDetected indicates the requested parent assignment would create a cycle.
	CodeTaskParentCycleDetected Code = "TASK_PARENT_CYCLE_DETECTED"
	// CodeTaskParentNotInProject indicates the requested parent is not a task of the same project.
	CodeTaskParentNotInProject Code = "TASK_PARENT_NOT_IN_PROJECT"
	// CodeTaskRefNotInProject indicates a sprint, task type or assignee is not part of the task's project.
	CodeTaskRefNotInProject Code = "TASK_REFERENCE_NOT_IN_PROJECT"
	// CodeTaskAssignmentModeInvalid indicates an invalid assignment_mode value.
	CodeTaskAssignmentModeInvalid Code = "TASK_ASSIGNMENT_MODE_INVALID"
	// CodeTaskDueTimeInvalid indicates a due_time that is not HH:MM or that has
	// no due_date to belong to.
	CodeTaskDueTimeInvalid Code = "TASK_DUE_TIME_INVALID"

	// CodeTaskTypeNotFound indicates the requested task type does not exist.
	CodeTaskTypeNotFound Code = "TASK_TYPE_NOT_FOUND"
	// CodeTaskTypeNameInvalid indicates an empty or invalid task type name.
	CodeTaskTypeNameInvalid Code = "TASK_TYPE_NAME_INVALID"
	// CodeTaskTypeIsSystem indicates an attempt to modify a system task type.
	CodeTaskTypeIsSystem Code = "TASK_TYPE_IS_SYSTEM"
	// CodeTaskTypeNameReserved indicates an attempt to use a reserved system type name.
	CodeTaskTypeNameReserved Code = "TASK_TYPE_NAME_RESERVED"
	// CodeTaskTypeIsDefault indicates an attempt to delete the project's default task type.
	CodeTaskTypeIsDefault Code = "TASK_TYPE_IS_DEFAULT"

	// CodeTaskStatusNotFound indicates the requested task status does not exist.
	CodeTaskStatusNotFound Code = "TASK_STATUS_NOT_FOUND"
	// CodeTaskStatusNameInvalid indicates an empty or invalid task status name.
	CodeTaskStatusNameInvalid Code = "TASK_STATUS_NAME_INVALID"
	// CodeTaskStatusCategoryInvalid indicates an invalid status category value.
	CodeTaskStatusCategoryInvalid Code = "TASK_STATUS_CATEGORY_INVALID"
	// CodeTaskStatusReorderInvalid indicates the provided status IDs do not match the project's statuses.
	CodeTaskStatusReorderInvalid Code = "TASK_STATUS_REORDER_INVALID"
	// CodeTaskStatusInUseByAutomation indicates the status is still referenced by an automation.
	CodeTaskStatusInUseByAutomation Code = "TASK_STATUS_IN_USE_BY_AUTOMATION"
	// CodeTaskStatusIsDefault indicates an attempt to delete the project's default task status.
	CodeTaskStatusIsDefault Code = "TASK_STATUS_IS_DEFAULT"

	// CodeVersionConflict means an If-Match precondition failed: the row was
	// changed since the version the caller named (HTTP 412).
	CodeVersionConflict Code = "VERSION_CONFLICT"

	// CodeSprintNotFound indicates the requested sprint does not exist.
	CodeSprintNotFound Code = "SPRINT_NOT_FOUND"
	// CodeSprintNameInvalid indicates an empty or invalid sprint name.
	CodeSprintNameInvalid Code = "SPRINT_NAME_INVALID"
	// CodeSprintStatusInvalid indicates an invalid sprint status value.
	CodeSprintStatusInvalid Code = "SPRINT_STATUS_INVALID"
	// CodeSprintDateRangeInvalid indicates a sprint end date before its start date.
	CodeSprintDateRangeInvalid Code = "SPRINT_DATE_RANGE_INVALID"
	// CodeSprintAlreadyComplete indicates the sprint is already completed.
	CodeSprintAlreadyComplete Code = "SPRINT_ALREADY_COMPLETE"

	// CodeViewNotFound indicates the requested sprint view does not exist.
	CodeViewNotFound Code = "VIEW_NOT_FOUND"
	// CodeViewNameInvalid indicates an empty or invalid view name.
	CodeViewNameInvalid Code = "VIEW_NAME_INVALID"
	// CodeViewTypeInvalid indicates an invalid view type value.
	CodeViewTypeInvalid Code = "VIEW_TYPE_INVALID"
	// CodeViewIsLastView indicates the view cannot be deleted because it is the last remaining view.
	CodeViewIsLastView Code = "VIEW_IS_LAST_VIEW"
	// CodeViewReorderInvalid indicates the provided view IDs do not match the interaction's views.
	CodeViewReorderInvalid Code = "VIEW_REORDER_INVALID"
	// CodeViewPluginConfigRequired indicates a view_type "plugin" was saved without a plugin_id/plugin_component pair.
	CodeViewPluginConfigRequired Code = "VIEW_PLUGIN_CONFIG_REQUIRED"

	// CodeCustomFieldNotFound indicates the requested custom field definition does not exist.
	CodeCustomFieldNotFound Code = "CUSTOM_FIELD_NOT_FOUND"
	// CodeCustomFieldKeyInvalid indicates an empty or invalid field key.
	CodeCustomFieldKeyInvalid Code = "CUSTOM_FIELD_KEY_INVALID"
	// CodeCustomFieldKeyTaken indicates the field key is already in use within the project.
	CodeCustomFieldKeyTaken Code = "CUSTOM_FIELD_KEY_TAKEN"
	// CodeCustomFieldTypeInvalid indicates an invalid field type value.
	CodeCustomFieldTypeInvalid Code = "CUSTOM_FIELD_TYPE_INVALID"
	// CodeCustomFieldNameInvalid indicates an empty or invalid display name.
	CodeCustomFieldNameInvalid Code = "CUSTOM_FIELD_NAME_INVALID"

	// CodeFileNotFound indicates the requested file record does not exist.
	CodeFileNotFound Code = "FILE_NOT_FOUND"
	// CodeAttachmentNotFound indicates the requested task attachment does not exist.
	CodeAttachmentNotFound Code = "ATTACHMENT_NOT_FOUND"
	// CodeUploadNotPending indicates the file is not in the pending upload state.
	CodeUploadNotPending Code = "ATTACHMENT_UPLOAD_NOT_PENDING"
	// CodeAttachmentInvalid indicates invalid input for creating an attachment.
	CodeAttachmentInvalid Code = "ATTACHMENT_INVALID"
	// CodeAttachmentTooLarge indicates the attachment exceeds the size that can be read inline.
	CodeAttachmentTooLarge Code = "ATTACHMENT_TOO_LARGE"
	// CodeAttachmentTypeBlocked reports a conversation upload whose extension is
	// on the workspace blacklist. The UI needs it separately from a generic
	// bad request because the only fix is a different file.
	CodeAttachmentTypeBlocked Code = "ATTACHMENT_TYPE_BLOCKED"
	// CodeAttachmentQuotaExceeded reports a message carrying more attached files,
	// or more bytes of them, than the workspace allows per turn.
	CodeAttachmentQuotaExceeded Code = "ATTACHMENT_QUOTA_EXCEEDED"
	// CodeAttachmentNotAuthor reports an attempt to remove a conversation file
	// someone else uploaded.
	CodeAttachmentNotAuthor Code = "ATTACHMENT_NOT_AUTHOR"
	// CodeMultipartUploadIDRequired indicates that a multipart upload_id was not provided.
	CodeMultipartUploadIDRequired Code = "ATTACHMENT_MULTIPART_UPLOAD_ID_REQUIRED"
	// CodeNotMultipartUpload indicates that an upload_id was provided for a non-multipart file.
	CodeNotMultipartUpload Code = "ATTACHMENT_NOT_MULTIPART_UPLOAD"
	// CodeUploadIDMismatch indicates that the provided upload_id does not match the stored one.
	CodeUploadIDMismatch Code = "ATTACHMENT_UPLOAD_ID_MISMATCH"
	// CodeMultipartPartsEmpty indicates that no parts were provided for a multipart complete request.
	CodeMultipartPartsEmpty Code = "ATTACHMENT_MULTIPART_PARTS_EMPTY"
	// CodePreviewUnsupported indicates the file's format has no in-app PDF
	// preview (only Office documents are converted; other types preview as
	// themselves or download).
	CodePreviewUnsupported Code = "PREVIEW_UNSUPPORTED_FORMAT"
	// CodePreviewUnavailable indicates the PDF preview could not be produced
	// (the converter is missing, failed, or timed out) — the client offers a
	// download instead.
	CodePreviewUnavailable Code = "PREVIEW_UNAVAILABLE"

	// CodeImageGenNotConfigured means no image provider is configured: the
	// admin settings row is empty and there is no IMAGE_PROVIDER_* fallback.
	CodeImageGenNotConfigured Code = "IMAGE_PROVIDER_NOT_CONFIGURED"
	// CodeImageGenInvalidSettings indicates the provider form was rejected
	// (bad URL shape, empty model, malformed size).
	CodeImageGenInvalidSettings Code = "IMAGE_PROVIDER_INVALID_SETTINGS"
	// CodeImageGenPromptInvalid indicates an empty or oversized generation
	// prompt.
	CodeImageGenPromptInvalid Code = "IMAGE_GENERATION_PROMPT_INVALID"
	// CodeImageGenFailed indicates the provider could not produce an image
	// (unreachable host, rejected key, empty answer).
	CodeImageGenFailed Code = "IMAGE_GENERATION_FAILED"

	// --- Agent web tools (web_search / web_fetch / save_page_to_knowledge) ---
	//
	// The three "why nothing came back" codes are deliberately separate: a model
	// told NOT_CONFIGURED tells the human to open admin settings, a model told
	// BLOCKED stops retrying, and a search that genuinely found nothing is not an
	// error at all — it answers 200 with status "empty".

	// CodeWebSearchNotConfigured means the chosen provider has no key or base URL
	// behind it, or a stored key cannot be decrypted on this instance.
	CodeWebSearchNotConfigured Code = "WEB_SEARCH_NOT_CONFIGURED"
	// CodeWebSearchDisabled means the deployment switch or this agent's own
	// switch is off, so no outbound search is allowed at all.
	CodeWebSearchDisabled Code = "WEB_SEARCH_DISABLED"
	// CodeWebSearchBlocked means the engine refused this deployment — a 429, a
	// captcha page, or an address the network guard will not dial.
	CodeWebSearchBlocked Code = "WEB_SEARCH_BLOCKED"
	// CodeWebSearchInvalidSettings indicates the admin form was rejected (an
	// unknown provider, a non-http URL, a limit outside its bounds).
	CodeWebSearchInvalidSettings Code = "WEB_SEARCH_INVALID_SETTINGS"
	// CodeWebSearchRateLimited means the agent spent its per-minute search or
	// page budget; the caller may retry later.
	CodeWebSearchRateLimited Code = "WEB_SEARCH_RATE_LIMITED"
	// CodeWebSearchFailed means the engine or the page could not be reached, or
	// answered with something unreadable.
	CodeWebSearchFailed Code = "WEB_SEARCH_FAILED"

	// CodeActivityNotFound indicates the requested activity entry does not exist.
	CodeActivityNotFound Code = "ACTIVITY_NOT_FOUND"
	// CodeActivityForbidden indicates the caller is not the author of the comment.
	CodeActivityForbidden Code = "ACTIVITY_FORBIDDEN"
	// CodeActivityNotAComment indicates the entry is system-generated and cannot be edited.
	CodeActivityNotAComment Code = "ACTIVITY_NOT_A_COMMENT"
	// CodeCommentContentInvalid indicates an empty or invalid comment content.
	CodeCommentContentInvalid Code = "ACTIVITY_COMMENT_CONTENT_INVALID"
	// CodeCommentActorUnidentified indicates the caller is the built-in system
	// actor, so there is no project member identity to attribute the comment to.
	CodeCommentActorUnidentified Code = "ACTIVITY_COMMENT_ACTOR_UNIDENTIFIED"

	// --- Task link errors ------------------------------------------------

	// CodeTaskLinkNotFound indicates the requested task link does not exist.
	CodeTaskLinkNotFound Code = "TASK_LINK_NOT_FOUND"
	// CodeTaskLinkSelf indicates an attempt to link a task to itself.
	CodeTaskLinkSelf Code = "TASK_LINK_CANNOT_LINK_TO_SELF"
	// CodeTaskLinkDuplicate indicates the relationship already exists.
	CodeTaskLinkDuplicate Code = "TASK_LINK_ALREADY_EXISTS"
	// CodeTaskLinkCrossProject indicates an attempt to link tasks from different projects.
	CodeTaskLinkCrossProject Code = "TASK_LINK_CROSS_PROJECT"

	// --- Document errors --------------------------------------------------

	// CodeDocNotFound indicates the requested document does not exist.
	CodeDocNotFound Code = "DOC_NOT_FOUND"
	// CodeDocTitleInvalid indicates an empty or invalid document title.
	CodeDocTitleInvalid Code = "DOC_TITLE_INVALID"
	// CodeDocLocked indicates the document is a locked managed copy: its
	// content and title change only through a push from its repository.
	CodeDocLocked Code = "DOC_LOCKED"
	// CodeDocLockNeedsSource indicates a lock was asked for on a document
	// that is not a managed copy (it has no source).
	CodeDocLockNeedsSource Code = "DOC_LOCK_NEEDS_SOURCE"
	// CodeDocPathInvalid indicates a document path with no title (empty, or
	// only slashes and spaces) or one that is too long.
	CodeDocPathInvalid Code = "DOC_PATH_INVALID"
	// CodeDocPathIsFolder indicates a document path whose last segment names
	// a folder.
	CodeDocPathIsFolder Code = "DOC_PATH_IS_FOLDER"
	// CodeDocPathChanged indicates a by-path write kept finding the path
	// changed by other writers while it wrote; the request can be retried.
	CodeDocPathChanged Code = "DOC_PATH_CHANGED"
	// CodeDocSourceInvalid indicates a source without a repository or path,
	// or with a field over 500 characters.
	CodeDocSourceInvalid Code = "DOC_SOURCE_INVALID"
	// CodeDocNoteInvalid indicates a write's note, client label or task
	// reference is longer than its limit.
	CodeDocNoteInvalid Code = "DOC_NOTE_INVALID"
	// CodeDocFolderNotFound indicates the requested document folder does not exist.
	CodeDocFolderNotFound Code = "DOC_FOLDER_NOT_FOUND"
	// CodeDocFolderNameInvalid indicates an empty or invalid folder name.
	CodeDocFolderNameInvalid Code = "DOC_FOLDER_NAME_INVALID"
	// CodeDocFolderNotInProject indicates the folder does not belong to the project.
	CodeDocFolderNotInProject Code = "DOC_FOLDER_NOT_IN_PROJECT"
	// CodeDocFolderSelfParent indicates a folder cannot be set as its own parent.
	CodeDocFolderSelfParent Code = "DOC_FOLDER_SELF_PARENT"
	// CodeDocFolderCycle indicates a move would put a folder inside its own subtree.
	CodeDocFolderCycle Code = "DOC_FOLDER_CYCLE"
	// CodeDocSnapshotNotFound indicates the requested snapshot does not exist.
	CodeDocSnapshotNotFound Code = "DOC_SNAPSHOT_NOT_FOUND"
	// CodeDocActivityNotFound indicates the requested doc activity does not exist.
	CodeDocActivityNotFound Code = "DOC_ACTIVITY_NOT_FOUND"
	// CodeDocActivityForbidden indicates the caller is not the author of the comment.
	CodeDocActivityForbidden Code = "DOC_ACTIVITY_FORBIDDEN"
	// CodeDocActivityNotAComment indicates the entry cannot be edited as a comment.
	CodeDocActivityNotAComment Code = "DOC_ACTIVITY_NOT_A_COMMENT"
	// CodeDocCommentContentInvalid indicates an empty or invalid comment content.
	CodeDocCommentContentInvalid Code = "DOC_COMMENT_CONTENT_INVALID"
	// CodeDocCommentActorUnidentified indicates the caller is the built-in
	// system actor, so there is no project member identity to attribute the
	// comment to.
	CodeDocCommentActorUnidentified Code = "DOC_COMMENT_ACTOR_UNIDENTIFIED"

	// CodeNotificationNotFound indicates the requested notification does not exist
	// or does not belong to the authenticated user.
	CodeNotificationNotFound Code = "NOTIFICATION_NOT_FOUND"
	// CodeNotificationInvalidCursor indicates a client-supplied pagination cursor failed to decode.
	CodeNotificationInvalidCursor Code = "NOTIFICATION_INVALID_CURSOR"

	// CodeGitHubIntegrationNotFound indicates the project has no GitHub integration configured.
	CodeGitHubIntegrationNotFound Code = "GITHUB_INTEGRATION_NOT_FOUND"
	// CodeGitHubRepositoryNotFound indicates the project has no linked GitHub repository.
	CodeGitHubRepositoryNotFound Code = "GITHUB_REPOSITORY_NOT_FOUND"
	// CodeGitHubPRNotFound indicates the pull request does not exist.
	CodeGitHubPRNotFound Code = "GITHUB_PR_NOT_FOUND"
	// CodeGitHubPRLinkNotFound indicates the task-PR link does not exist.
	CodeGitHubPRLinkNotFound Code = "GITHUB_PR_LINK_NOT_FOUND"
	// CodeGitHubPRAlreadyLinked indicates the pull request is already linked to the task.
	CodeGitHubPRAlreadyLinked Code = "GITHUB_PR_ALREADY_LINKED"
	// CodeGitHubInvalidToken indicates the GitHub personal access token was rejected.
	CodeGitHubInvalidToken Code = "GITHUB_INVALID_TOKEN"
	// CodeGitHubWebhookURLRequired indicates the service has no public webhook URL configured.
	CodeGitHubWebhookURLRequired Code = "GITHUB_WEBHOOK_URL_REQUIRED"
	// CodeGitHubRepoNotAccessible indicates the GitHub repository was not found
	// or the PAT does not have access.
	CodeGitHubRepoNotAccessible Code = "GITHUB_REPO_NOT_ACCESSIBLE"
	// CodeGitHubRepoAlreadyLinked indicates the repository is already linked
	// to the project.
	CodeGitHubRepoAlreadyLinked Code = "GITHUB_REPO_ALREADY_LINKED"
	// CodeGitHubWebhookCreationFailed indicates that creating a webhook on the
	// GitHub repository failed.
	CodeGitHubWebhookCreationFailed Code = "GITHUB_WEBHOOK_CREATION_FAILED"
	// CodeGitHubWebhookURLNotPublic indicates the configured webhook URL is not
	// reachable from the public internet (e.g. localhost).
	CodeGitHubWebhookURLNotPublic Code = "GITHUB_WEBHOOK_URL_NOT_PUBLIC"
	// CodeGitHubBranchAlreadyLinked indicates the branch is already linked to the task.
	CodeGitHubBranchAlreadyLinked Code = "GITHUB_BRANCH_ALREADY_LINKED"
	// CodeGitHubTokenInsufficientPermissions indicates the PAT does not have the
	// required permissions to perform the GitHub API operation (e.g. creating a branch).
	CodeGitHubTokenInsufficientPermissions Code = "GITHUB_TOKEN_INSUFFICIENT_PERMISSIONS"

	// CodeAPIKeyNotFound indicates the requested API key was not found.
	CodeAPIKeyNotFound Code = "API_KEY_NOT_FOUND"
	// CodeAPIKeyRevoked indicates the API key has been revoked.
	CodeAPIKeyRevoked Code = "API_KEY_REVOKED"
	// CodeAPIKeyExpired indicates the API key has expired.
	CodeAPIKeyExpired Code = "API_KEY_EXPIRED"
	// CodeAPIKeyNameInvalid indicates an empty or invalid API key name.
	CodeAPIKeyNameInvalid Code = "API_KEY_NAME_INVALID"
	// CodeAPIKeyNameTooLong indicates the API key name exceeds the maximum length.
	CodeAPIKeyNameTooLong Code = "API_KEY_NAME_TOO_LONG"

	// CodePluginNotFound indicates the requested plugin does not exist.
	CodePluginNotFound Code = "PLUGIN_NOT_FOUND"
	// CodePluginNameTaken indicates a plugin with the same reverse-DNS name is already installed.
	CodePluginNameTaken Code = "PLUGIN_NAME_TAKEN"
	// CodePluginAlreadyUpToDate indicates the marketplace version matches the installed version.
	CodePluginAlreadyUpToDate Code = "PLUGIN_ALREADY_UP_TO_DATE"
	// CodePluginDowngradeNotAllowed indicates the marketplace version is older than the installed version.
	CodePluginDowngradeNotAllowed Code = "PLUGIN_DOWNGRADE_NOT_ALLOWED"
	// CodePluginIncompatibleHostVersion indicates the plugin manifest's
	// minCoreVersion is newer than the running Interstorm PRO build.
	CodePluginIncompatibleHostVersion Code = "PLUGIN_INCOMPATIBLE_HOST_VERSION"
	// CodePayloadTooLarge indicates the request body exceeds the server's size limit.
	CodePayloadTooLarge Code = "PAYLOAD_TOO_LARGE"

	// --- Agent errors -------------------------------------------------------

	// CodeAgentNotFound indicates the requested agent does not exist.
	CodeAgentNotFound Code = "AGENT_NOT_FOUND"
	// CodeAgentHandleTaken indicates the handle is already in use.
	CodeAgentHandleTaken Code = "AGENT_HANDLE_TAKEN"
	// CodeAgentHandleInvalid indicates the handle is empty or malformed.
	CodeAgentHandleInvalid Code = "AGENT_HANDLE_INVALID"
	// CodeAgentNameInvalid indicates the agent name is empty or invalid.
	CodeAgentNameInvalid Code = "AGENT_NAME_INVALID"
	// CodeAgentTypeNotFound indicates the requested agent type does not exist.
	CodeAgentTypeNotFound Code = "AGENT_TYPE_NOT_FOUND"
	// CodeAgentTypeInvalid indicates agent_type is not one of the supported values.
	CodeAgentTypeInvalid Code = "AGENT_TYPE_INVALID"
	// CodeAgentACPProviderInvalid indicates acp_provider is not one of the supported values.
	CodeAgentACPProviderInvalid Code = "AGENT_ACP_PROVIDER_INVALID"
	// CodeAgentFieldNotSupportedForType indicates an LLM-only field was set on an ACP or provider_cli agent.
	CodeAgentFieldNotSupportedForType Code = "AGENT_FIELD_NOT_SUPPORTED_FOR_TYPE"
	// CodeAgentACPCommandRequired indicates acp_command is required for the given acp_provider.
	CodeAgentACPCommandRequired Code = "AGENT_ACP_COMMAND_REQUIRED"
	// CodeAgentACPModelInvalid indicates acp_model or acp_effort is too long or has control characters.
	CodeAgentACPModelInvalid Code = "AGENT_ACP_MODEL_INVALID"
	// CodeAgentChatLLMRequired indicates a chat agent was created without a
	// complete LLM configuration (provider, model, api key, base url).
	CodeAgentChatLLMRequired Code = "AGENT_CHAT_LLM_REQUIRED"
	// CodeAgentCodeInterpreterRequiresChat indicates Code Interpreter mode was
	// requested for a conversation whose agent is not a chat agent.
	CodeAgentCodeInterpreterRequiresChat Code = "AGENT_CODE_INTERPRETER_REQUIRES_CHAT_AGENT"
	// CodeAgentMCPServerNotFound indicates the requested MCP server does not exist.
	CodeAgentMCPServerNotFound Code = "AGENT_MCP_SERVER_NOT_FOUND"
	// CodeAgentSkillNotFound indicates the requested skill does not exist.
	CodeAgentSkillNotFound Code = "AGENT_SKILL_NOT_FOUND"
	// CodeAgentMemoryNotFound indicates the requested memory does not exist
	// (or belongs to another agent — the two are deliberately indistinguishable).
	CodeAgentMemoryNotFound Code = "AGENT_MEMORY_NOT_FOUND"
	// CodeAgentMemoryContentInvalid indicates a memory's content was empty
	// after trimming, or longer than the allowed maximum.
	CodeAgentMemoryContentInvalid Code = "AGENT_MEMORY_CONTENT_INVALID"
	// CodeAgentMemoryFileNotFound indicates the requested memory file does not
	// exist, or belongs to another agent or another memory — the three are
	// deliberately indistinguishable, as they are for a memory itself.
	CodeAgentMemoryFileNotFound Code = "AGENT_MEMORY_FILE_NOT_FOUND"
	// CodeAgentMemoryFileCountExceeded indicates the memory would hold more
	// files than one memory may carry.
	CodeAgentMemoryFileCountExceeded Code = "AGENT_MEMORY_FILE_COUNT_EXCEEDED"
	// CodeAgentMemoryFilesUnsupported indicates this instance was wired without
	// a memory-file store, so a memory can carry text but no files.
	CodeAgentMemoryFilesUnsupported Code = "AGENT_MEMORY_FILES_UNSUPPORTED"
	// CodeAgentSkillNameReserved indicates the skill name collides with a name reserved for internal agent scaffolding.
	CodeAgentSkillNameReserved Code = "AGENT_SKILL_NAME_RESERVED"
	// CodeAgentSkillNameInvalid indicates the skill name is empty, ".", "..", or
	// contains a path separator — any of which could escape the on-disk
	// directory a skill's SKILL.md is written under.
	CodeAgentSkillNameInvalid Code = "AGENT_SKILL_NAME_INVALID"
	// CodeAgentSkillAlreadyAttached indicates the agent already has a skill
	// attached from this catalog package.
	CodeAgentSkillAlreadyAttached Code = "AGENT_SKILL_ALREADY_ATTACHED"
	// CodeSkillPackageNotFound indicates the requested catalog entry does not
	// exist.
	CodeSkillPackageNotFound Code = "SKILL_PACKAGE_NOT_FOUND"
	// CodeSkillPackageManifestInvalid indicates SKILL.md exists but its
	// frontmatter cannot be used (no name, unclosed block, unusable version).
	CodeSkillPackageManifestInvalid Code = "SKILL_PACKAGE_MANIFEST_INVALID"
	// CodeSkillPackageManifestMissing indicates the imported file set has no
	// SKILL.md at the skill's root.
	CodeSkillPackageManifestMissing Code = "SKILL_PACKAGE_MANIFEST_MISSING"
	// CodeSkillPackageTooLarge indicates the package (or one file in it)
	// exceeds the catalog's size limits.
	CodeSkillPackageTooLarge Code = "SKILL_PACKAGE_TOO_LARGE"
	// CodeSkillPackageSourceUnsupported indicates the requested import source
	// cannot be fetched: an unsupported Git host, a non-https URL, or an
	// unreadable archive.
	CodeSkillPackageSourceUnsupported Code = "SKILL_PACKAGE_SOURCE_UNSUPPORTED"
	// CodeSkillPackageFetchFailed indicates the repository artifact could not
	// be downloaded (missing repository/ref, rate limit, network failure).
	CodeSkillPackageFetchFailed Code = "SKILL_PACKAGE_FETCH_FAILED"
	// CodeSkillPackageNameReserved indicates the manifest's name collides with
	// a name Interstorm PRO reserves for its own trigger scaffolding.
	CodeSkillPackageNameReserved Code = "SKILL_PACKAGE_NAME_RESERVED"
	// CodeSkillPackageEmpty indicates the import produced no files.
	CodeSkillPackageEmpty Code = "SKILL_PACKAGE_EMPTY"
	// CodeSkillPackageInUse indicates the entry is still attached to at least
	// one agent and the caller did not confirm detaching them.
	CodeSkillPackageInUse Code = "SKILL_PACKAGE_IN_USE"
	// CodeAgentNotSupportedForACPAgent indicates an MCP server/skill/env var operation was attempted on an ACP-type agent.
	CodeAgentNotSupportedForACPAgent Code = "AGENT_NOT_SUPPORTED_FOR_ACP_AGENT"
	// CodeAgentConversationNotFound indicates the requested conversation does not exist.
	CodeAgentConversationNotFound Code = "AGENT_CONVERSATION_NOT_FOUND"
	// CodeAgentConversationNotRunning indicates the conversation is not in a runnable state.
	CodeAgentConversationNotRunning Code = "AGENT_CONVERSATION_NOT_RUNNING"
	// CodeAgentConversationAlreadyStopped indicates the conversation is already stopped/finished.
	CodeAgentConversationAlreadyStopped Code = "AGENT_CONVERSATION_ALREADY_STOPPED"
	// CodeAgentConversationBusy indicates a chat reply was sent while the agent is still responding to the previous one.
	CodeAgentConversationBusy Code = "AGENT_CONVERSATION_BUSY"
	// CodeAgentConversationNotRegenerable indicates there is no finished turn to
	// replay: the conversation is still running/queued, or it never held a
	// user_message (see agentdom.Service.RegenerateConversation).
	CodeAgentConversationNotRegenerable Code = "AGENT_CONVERSATION_NOT_REGENERABLE"
	// CodeAgentParallelismLimitReached indicates a new chat message would
	// exceed the agent's parallelism_limit of simultaneously running
	// conversations. Carries Details["running"]/["limit"] (see
	// apierr.NewWithDetails) so the client can show the current counts and
	// offer to queue the message or send it anyway (on_busy=queue|force).
	CodeAgentParallelismLimitReached Code = "AGENT_PARALLELISM_LIMIT_REACHED"
	// CodeAgentEnvironmentFolderBusy indicates a new chat message would
	// start a conversation in an environment folder another conversation
	// (from any agent) is already running in. Carries
	// Details["environment_id"] (see apierr.NewWithDetails) so the client
	// can offer to queue the message or send it anyway
	// (on_busy=queue|force) — same contract as CodeAgentParallelismLimitReached,
	// just a different reason for being busy.
	CodeAgentEnvironmentFolderBusy Code = "AGENT_ENVIRONMENT_FOLDER_BUSY"
	// CodeAgentOnBusyInvalid indicates on_busy was set to something other
	// than "", "queue", or "force".
	CodeAgentOnBusyInvalid Code = "AGENT_ON_BUSY_INVALID"
	// CodeAgentConversationInvalidCursor indicates a client-supplied pagination cursor failed to decode.
	CodeAgentConversationInvalidCursor Code = "AGENT_CONVERSATION_INVALID_CURSOR"
	// CodeAgentActivityInvalidCursor indicates a client-supplied activity feed pagination cursor failed to decode.
	CodeAgentActivityInvalidCursor Code = "AGENT_ACTIVITY_INVALID_CURSOR"
	// CodeAgentConversationEventInvalidCursor indicates a client-supplied conversation-events window cursor failed to decode.
	CodeAgentConversationEventInvalidCursor Code = "AGENT_CONVERSATION_EVENT_INVALID_CURSOR"
	// CodeAgentChatSessionNotFound indicates the requested chat session does not exist.
	CodeAgentChatSessionNotFound Code = "AGENT_CHAT_SESSION_NOT_FOUND"
	// CodeAgentEnvVarNotFound indicates the requested environment variable does not exist.
	CodeAgentEnvVarNotFound Code = "AGENT_ENV_VAR_NOT_FOUND"
	// CodeAgentEnvVarKeyTaken indicates the environment variable key is already in use on this agent.
	CodeAgentEnvVarKeyTaken Code = "AGENT_ENV_VAR_KEY_TAKEN"
	// CodeAgentEnvVarKeyInvalid indicates the environment variable key is malformed.
	CodeAgentEnvVarKeyInvalid Code = "AGENT_ENV_VAR_KEY_INVALID"
	// CodeAgentEnvVarKeyReserved indicates the environment variable key collides with an internal sandbox variable.
	CodeAgentEnvVarKeyReserved Code = "AGENT_ENV_VAR_KEY_RESERVED"
	// CodeAgentDefaultEnvironmentInvalid indicates default_environment_id does not
	// resolve to a static environment in the agent's own project, or was set on a
	// global-scope agent (which has no single project to default from).
	CodeAgentDefaultEnvironmentInvalid Code = "AGENT_DEFAULT_ENVIRONMENT_INVALID"
	// CodeAgentDefaultFolderInvalid indicates default_folder_id does not
	// resolve to a folder belonging to the agent's own
	// default_environment_id, was set without a default_environment_id
	// also set, or was set on a global-scope agent.
	CodeAgentDefaultFolderInvalid Code = "AGENT_DEFAULT_FOLDER_INVALID"
	// CodeAgentParallelismLimitUnsupported indicates parallelism_limit > 1
	// was requested for an agent that can't safely run more than one
	// conversation at once (an ACP-type agent, or one attached to a shared
	// default_environment_id) — see agentdom.ErrParallelismLimitRequiresIsolatedSandbox.
	CodeAgentParallelismLimitUnsupported Code = "AGENT_PARALLELISM_LIMIT_UNSUPPORTED"
	// CodeAgentCLIProviderInvalid indicates cli_provider is not one of the supported values.
	CodeAgentCLIProviderInvalid Code = "AGENT_CLI_PROVIDER_INVALID"
	// CodeAgentCLIAuthModeInvalid indicates cli_auth_mode is not one of the supported values.
	CodeAgentCLIAuthModeInvalid Code = "AGENT_CLI_AUTH_MODE_INVALID"
	// CodeAgentCLIProviderNoAPIKeyAuth indicates cli_auth_mode=api_key was requested for a
	// cli_provider with no known non-interactive API-key auth path.
	CodeAgentCLIProviderNoAPIKeyAuth Code = "AGENT_CLI_PROVIDER_NO_API_KEY_AUTH"
	// CodeAgentDefaultEnvironmentRequiredForCLIProvider indicates a provider_cli agent was
	// created/updated, or a conversation started for one, without a default_environment_id
	// resolving to a real environment.
	CodeAgentDefaultEnvironmentRequiredForCLIProvider Code = "AGENT_DEFAULT_ENVIRONMENT_REQUIRED_FOR_CLI_PROVIDER"
	// CodeAgentCLIProviderNotSupportedForGlobalAgents indicates agent_type=provider_cli was
	// requested for a global-scope agent.
	CodeAgentCLIProviderNotSupportedForGlobalAgents Code = "AGENT_CLI_PROVIDER_NOT_SUPPORTED_FOR_GLOBAL_AGENTS"
	// CodeAgentNotProviderCLI indicates VerifyCLILogin (or another provider_cli-only
	// operation) was called on an agent whose agent_type isn't provider_cli.
	CodeAgentNotProviderCLI Code = "AGENT_NOT_PROVIDER_CLI"
	// CodeAgentRagModeInvalid indicates rag_mode is not one of the supported
	// values ("off", "auto") — see agentdom.NormalizeRagMode.
	CodeAgentRagModeInvalid Code = "AGENT_RAG_MODE_INVALID"

	// --- Knowledge base errors (phase 4, tasks 4.4/4.5) -----------------------

	// CodeKnowledgeNotFound indicates the requested knowledge base or document
	// does not exist (or the document belongs to another base).
	CodeKnowledgeNotFound Code = "KNOWLEDGE_NOT_FOUND"
	// CodeKnowledgeNameTaken indicates another base already uses the name.
	// Names are unique across the workspace, case-insensitively.
	CodeKnowledgeNameTaken Code = "KNOWLEDGE_NAME_TAKEN"
	// CodeKnowledgeDisabled indicates the deployment has no kb-db configured,
	// so the feature is off rather than broken.
	CodeKnowledgeDisabled Code = "KNOWLEDGE_DISABLED"
	// CodeKnowledgeDocumentDuplicate indicates a second upload of content the
	// base already holds (same sha256). Re-uploading the same file is a no-op
	// in the normal path; this is the race that slips past it.
	CodeKnowledgeDocumentDuplicate Code = "KNOWLEDGE_DOCUMENT_DUPLICATE"
	// CodeKnowledgeFileTooLarge indicates an upload above the ingestion
	// parser's input limit.
	CodeKnowledgeFileTooLarge Code = "KNOWLEDGE_FILE_TOO_LARGE"
	// CodeKnowledgeFileUnsupported indicates a file whose format no parser
	// understands (anything but text, Markdown, PDF, DOCX and similar).
	CodeKnowledgeFileUnsupported Code = "KNOWLEDGE_FILE_UNSUPPORTED"
	// CodeKnowledgeFileEmpty indicates an empty upload or one with no
	// extractable text.
	CodeKnowledgeFileEmpty Code = "KNOWLEDGE_FILE_EMPTY"
	// CodeKnowledgeSourceUnreachable indicates a link the fetcher could not
	// read: DNS, TLS, a timeout, an error status, or an address the fetcher
	// refuses to reach (anything that is not on the public internet).
	CodeKnowledgeSourceUnreachable Code = "KNOWLEDGE_SOURCE_UNREACHABLE"
	// CodeKnowledgeSourceTooLarge indicates a page above the fetcher's body
	// limit.
	CodeKnowledgeSourceTooLarge Code = "KNOWLEDGE_SOURCE_TOO_LARGE"

	// --- Git integration errors (see docs/ai-agent/git-agent-workflow.md) ---

	// CodeGitNotFound indicates the repository, identity or webhook endpoint does not exist.
	CodeGitNotFound Code = "GIT_NOT_FOUND"
	// CodeGitAlreadyLinked indicates the project already linked this repository.
	CodeGitAlreadyLinked Code = "GIT_ALREADY_LINKED"
	// CodeGitNoIdentity indicates no bot identity is set up that can act on the repository.
	CodeGitNoIdentity Code = "GIT_NO_IDENTITY"
	// CodeGitProviderUnavailable indicates the provider plugin is not installed, enabled or answering.
	CodeGitProviderUnavailable Code = "GIT_PROVIDER_UNAVAILABLE"
	// CodeGitRepositoryNotVisible indicates none of the connections offered can see the repository.
	CodeGitRepositoryNotVisible Code = "GIT_REPOSITORY_NOT_VISIBLE"
	// CodeGitAccessNotGranted indicates the identity cannot see the repository because it has not been
	// granted access to the repository's owner (for example the GitHub App is not installed there).
	CodeGitAccessNotGranted Code = "GIT_ACCESS_NOT_GRANTED"
	// CodeGitIdentityExists indicates the agent already has its own identity for the provider.
	CodeGitIdentityExists Code = "GIT_IDENTITY_EXISTS"
	// CodeGitIdentityRequired indicates several connections could serve the request and the caller must choose one.
	CodeGitIdentityRequired Code = "GIT_IDENTITY_REQUIRED"
	// CodeGitSetupInvalid indicates the identity-setup state is unknown, expired, already used or someone else's.
	CodeGitSetupInvalid Code = "GIT_SETUP_INVALID"
	// CodeGitPublicURLRequired indicates PUBLIC_URL is not configured, so webhook and redirect URLs cannot be built.
	CodeGitPublicURLRequired Code = "GIT_PUBLIC_URL_REQUIRED"
	// CodeGitDescriptionTooLong indicates a repository description is longer than allowed.
	CodeGitDescriptionTooLong Code = "GIT_DESCRIPTION_TOO_LONG"
	// CodeGitProviderRejected indicates the platform refused the request (the identity lacks access, a conflict).
	CodeGitProviderRejected Code = "GIT_PROVIDER_REJECTED"

	// --- Environment errors (static environments — see
	// docs/ai-agent/environment-management.md) --------------------------------

	// CodeEnvironmentNotFound indicates the requested environment does not exist.
	CodeEnvironmentNotFound Code = "ENVIRONMENT_NOT_FOUND"
	// CodeEnvironmentSlugTaken indicates the environment slug is already in use in this project.
	CodeEnvironmentSlugTaken Code = "ENVIRONMENT_SLUG_TAKEN"
	// CodeEnvironmentNameInvalid indicates the environment name is empty or invalid.
	CodeEnvironmentNameInvalid Code = "ENVIRONMENT_NAME_INVALID"
	// CodeEnvironmentNotRunning indicates an operation that requires a live
	// container (exec, terminal, heartbeat) targeted an environment that isn't
	// currently running.
	CodeEnvironmentNotRunning Code = "ENVIRONMENT_NOT_RUNNING"
	// CodeEnvironmentBusy indicates a start/stop/delete was requested while the
	// environment is already mid-transition.
	CodeEnvironmentBusy Code = "ENVIRONMENT_BUSY"
	// CodeEnvironmentCPULimitInvalid indicates the requested cpu_limit override
	// is unparseable or below the minimum (100m).
	CodeEnvironmentCPULimitInvalid Code = "ENVIRONMENT_CPU_LIMIT_INVALID"
	// CodeEnvironmentMemoryLimitInvalid indicates the requested memory_limit
	// override is unparseable or below the minimum (256Mi).
	CodeEnvironmentMemoryLimitInvalid Code = "ENVIRONMENT_MEMORY_LIMIT_INVALID"
	// CodeEnvironmentFolderNotFound indicates the requested environment folder does not exist.
	CodeEnvironmentFolderNotFound Code = "ENVIRONMENT_FOLDER_NOT_FOUND"
	// CodeEnvironmentFolderPathTaken indicates a folder with this path already exists in this environment.
	CodeEnvironmentFolderPathTaken Code = "ENVIRONMENT_FOLDER_PATH_TAKEN"
	// CodeEnvironmentFolderPathInvalid indicates the folder path is not an absolute path.
	CodeEnvironmentFolderPathInvalid Code = "ENVIRONMENT_FOLDER_PATH_INVALID"
	// CodeEnvironmentSSHKeyNotFound indicates the requested SSH key does not exist.
	CodeEnvironmentSSHKeyNotFound Code = "ENVIRONMENT_SSH_KEY_NOT_FOUND"
	// CodeEnvironmentSSHKeyInvalid indicates the supplied public key is not a valid SSH public key.
	CodeEnvironmentSSHKeyInvalid Code = "ENVIRONMENT_SSH_KEY_INVALID"
	// CodeEnvironmentSSHKeyFingerprintTaken indicates this public key is already registered on this environment.
	CodeEnvironmentSSHKeyFingerprintTaken Code = "ENVIRONMENT_SSH_KEY_FINGERPRINT_TAKEN"
	// CodeEnvironmentPortForwardNotFound indicates the requested port forward does not exist.
	CodeEnvironmentPortForwardNotFound Code = "ENVIRONMENT_PORT_FORWARD_NOT_FOUND"
	// CodeEnvironmentPortForwardContainerPortInvalid indicates the container port is not between 1 and 65535.
	CodeEnvironmentPortForwardContainerPortInvalid Code = "ENVIRONMENT_PORT_FORWARD_CONTAINER_PORT_INVALID"
	// CodeEnvironmentPortForwardContainerPortTaken indicates a port forward for this container port already exists on this environment.
	CodeEnvironmentPortForwardContainerPortTaken Code = "ENVIRONMENT_PORT_FORWARD_CONTAINER_PORT_TAKEN"

	// --- Site errors (the Sites section — Astro sites of a project, see
	// migration 000132_sites.sql) ----------------------------------------------

	// CodeSiteModuleDisabled indicates the project's sites module is switched off
	// (projects.sites_enabled, migration 000155): a super admin turns it on, and
	// until then every project-scoped sites route refuses this — published sites
	// and their form intake keep working, because they are not this API.
	CodeSiteModuleDisabled Code = "SITE_MODULE_DISABLED"
	// CodeSiteNotFound indicates the requested site does not exist in this project.
	CodeSiteNotFound Code = "SITE_NOT_FOUND"
	// CodeSiteSlugTaken indicates another live site of the instance already uses
	// the slug (a site's address is {slug}.<base domain>, so it is instance-wide).
	CodeSiteSlugTaken Code = "SITE_SLUG_TAKEN"
	// CodeSiteNameInvalid indicates the site name is empty or too long.
	CodeSiteNameInvalid Code = "SITE_NAME_INVALID"
	// CodeSiteSlugInvalid indicates the slug is not 1-63 lowercase letters, digits or
	// single dashes, or is a host label the instance reserves for itself.
	CodeSiteSlugInvalid Code = "SITE_SLUG_INVALID"
	// CodeStarterUnsupported indicates the chosen Astro starter is not in the supported set.
	CodeStarterUnsupported Code = "STARTER_UNSUPPORTED"
	// CodeSiteNotReady indicates an operation that needs a scaffolded workspace
	// (publish, content editing) targeted a site that is still creating or ended in error.
	CodeSiteNotReady Code = "SITE_NOT_READY"
	// CodeSiteNotRetryable indicates a provisioning retry was requested for a site that did not end in error.
	CodeSiteNotRetryable Code = "SITE_NOT_RETRYABLE"
	// CodeSiteHostingModeInvalid indicates the hosting mode is neither 'interstorm' nor 'external'.
	CodeSiteHostingModeInvalid Code = "SITE_HOSTING_MODE_INVALID"
	// CodeSiteDomainInvalid indicates the site's domain is not a valid hostname (no scheme, port or path).
	CodeSiteDomainInvalid Code = "SITE_DOMAIN_INVALID"
	// CodeSitePublicURLInvalid indicates the site's public URL is not an http(s) URL with a host.
	CodeSitePublicURLInvalid Code = "SITE_PUBLIC_URL_INVALID"
	// CodeSiteHostingUnavailable indicates the deployment has no Interstorm site hosting configured (no INTERSTORM_SITES_BASE_DOMAIN / hosting collaborators wired).
	CodeSiteHostingUnavailable Code = "SITE_HOSTING_UNAVAILABLE"
	// CodeSiteDomainConnectUnsupported indicates the connect-domain wizard was requested on an 'external' site — it applies to Interstorm-hosted sites only.
	CodeSiteDomainConnectUnsupported Code = "SITE_DOMAIN_CONNECT_UNSUPPORTED"
	// CodeSSHWebServerUnavailable indicates the SSH web-server wizard has no client wired.
	CodeSSHWebServerUnavailable Code = "SSH_WEB_SERVER_UNAVAILABLE"
	// CodeSSHWebServerUndetected indicates the target has none of the supported web servers installed (caddy, nginx or apache).
	CodeSSHWebServerUndetected Code = "SSH_WEB_SERVER_UNDETECTED"
	// CodeSSHWebServerSetupFailed indicates the web-server setup on the target failed (refused config, unreachable server).
	CodeSSHWebServerSetupFailed Code = "SSH_WEB_SERVER_SETUP_FAILED"
	// CodePublishTargetNotFound indicates the requested publish target does not exist or is not visible to this project.
	CodePublishTargetNotFound Code = "PUBLISH_TARGET_NOT_FOUND"
	// CodePublishTargetNameTaken indicates a publish target with this name already exists.
	CodePublishTargetNameTaken Code = "PUBLISH_TARGET_NAME_TAKEN"
	// CodePublishTargetNameInvalid indicates the publish target name is empty or too long.
	CodePublishTargetNameInvalid Code = "PUBLISH_TARGET_NAME_INVALID"
	// CodePublishTargetKindInvalid indicates the publish target kind is neither 'ssh' nor 'http'.
	CodePublishTargetKindInvalid Code = "PUBLISH_TARGET_KIND_INVALID"
	// CodePublishTargetConfigInvalid indicates the publish target config is incomplete or invalid for its kind.
	CodePublishTargetConfigInvalid Code = "PUBLISH_TARGET_CONFIG_INVALID"
	// CodeDeployNotFound indicates the requested deploy ledger row does not exist.
	CodeDeployNotFound Code = "DEPLOY_NOT_FOUND"
	// CodeDeployNotRollbackable indicates the deploy row cannot be rolled back to — only a successful deploy with a recorded commit qualifies (slice G).
	CodeDeployNotRollbackable Code = "DEPLOY_NOT_ROLLBACKABLE"
	// CodePublishFailed indicates the publish pass failed — a failed astro build in the site's environment or a refused/failed ship to the target.
	CodePublishFailed Code = "PUBLISH_FAILED"
	// CodePublishTargetRequired indicates the publish request carried no target.
	CodePublishTargetRequired Code = "PUBLISH_TARGET_REQUIRED"
	// CodeSiteLeadsUnavailable indicates the lead intake cannot be provisioned — the automation/task collaborators are not wired.
	CodeSiteLeadsUnavailable Code = "SITE_LEADS_UNAVAILABLE"
	// CodeLeadRoutingTargetForbidden indicates the caller is not a member of the project the site's leads would be routed into (slice H).
	CodeLeadRoutingTargetForbidden Code = "LEAD_ROUTING_TARGET_FORBIDDEN"
	// CodeLeadAssigneeInvalid indicates the lead routing's default assignee is not a member of the routing's target project.
	CodeLeadAssigneeInvalid Code = "LEAD_ASSIGNEE_INVALID"
	// CodeLeadTaskTypeInvalid indicates the lead routing's task type is not a task type of the target project.
	CodeLeadTaskTypeInvalid Code = "LEAD_TASK_TYPE_INVALID"
	// CodeLeadDueDaysInvalid indicates the lead routing's due offset is outside 0..365 days.
	CodeLeadDueDaysInvalid Code = "LEAD_DUE_DAYS_INVALID"
	// CodeLeadNotifyEmailsInvalid indicates the lead notification recipient list is malformed or too long.
	CodeLeadNotifyEmailsInvalid Code = "LEAD_NOTIFY_EMAILS_INVALID"
	// CodeLeadNotifyMailboxMissing indicates the lead notification was asked for but the target project has no mailbox allowed to send.
	CodeLeadNotifyMailboxMissing Code = "LEAD_NOTIFY_MAILBOX_MISSING"
	// CodeContentCollectionNotFound indicates the site has no content collection with this name (the schema dump is the source of truth).
	CodeContentCollectionNotFound Code = "CONTENT_COLLECTION_NOT_FOUND"
	// CodeContentPathInvalid indicates the content entry path is empty, absolute, traverses out of the collection or carries an unknown extension.
	CodeContentPathInvalid Code = "CONTENT_PATH_INVALID"
	// CodeContentEntryInvalid indicates the content entry failed the collection's schema validation.
	CodeContentEntryInvalid Code = "CONTENT_ENTRY_INVALID"
	// CodeContentExecFailed indicates the content operation failed inside the site's environment.
	CodeContentExecFailed Code = "CONTENT_EXEC_FAILED"
	// CodePreviewFailed indicates the site's astro dev server did not come up inside its environment.
	CodePreviewFailed Code = "PREVIEW_FAILED"
	// CodeSiteImageInvalid indicates the site image name or content was refused by the image library.
	CodeSiteImageInvalid Code = "SITE_IMAGE_INVALID"
	// CodeSiteImageTooLarge indicates the uploaded site image exceeded the library's size cap.
	CodeSiteImageTooLarge Code = "SITE_IMAGE_TOO_LARGE"
	// CodeSiteImageNotFound indicates the site image library holds no such image.
	CodeSiteImageNotFound Code = "SITE_IMAGE_NOT_FOUND"
	// CodeSiteImageMetadataInvalid indicates the image metadata patch failed its shape validation.
	CodeSiteImageMetadataInvalid Code = "SITE_IMAGE_METADATA_INVALID"
	// CodeSiteNoRepository indicates the operation needs a Git repository
	// linked to the site (the agent workspace commit pushes to it).
	CodeSiteNoRepository Code = "SITE_NO_REPOSITORY"
	// CodeSiteImportURLInvalid indicates the import source is not a public http(s) URL with a host (slice L).
	CodeSiteImportURLInvalid Code = "SITE_IMPORT_URL_INVALID"
	// CodeSiteImportUnreachable indicates the import source could not be read — refused, timed out, non-2xx or oversized (slice L).
	CodeSiteImportUnreachable Code = "SITE_IMPORT_UNREACHABLE"
	// CodeSiteImportNothingDiscovered indicates the source announces no importable pages, so the wizard has no tree to show (slice L).
	CodeSiteImportNothingDiscovered Code = "SITE_IMPORT_NOTHING_DISCOVERED"
	// CodeSiteImportRobotsBlocked indicates the source's robots.txt disallows importing the selected pages (slice L).
	CodeSiteImportRobotsBlocked Code = "SITE_IMPORT_ROBOTS_BLOCKED"
	// CodeSiteImportPagesInvalid indicates an import request with no pages, pages off the source site, or more pages than one pass may take (slice L).
	CodeSiteImportPagesInvalid Code = "SITE_IMPORT_PAGES_INVALID"
	// CodeSiteImportNotFound indicates the requested import ledger row does not exist for this site (slice L).
	CodeSiteImportNotFound Code = "SITE_IMPORT_NOT_FOUND"
	// CodeSiteImportInProgress indicates the site already has an import awaiting or mid-pass (slice L).
	CodeSiteImportInProgress Code = "SITE_IMPORT_IN_PROGRESS"
	// CodeSiteImportFailed indicates the import pass could not write the selection at all (slice L).
	CodeSiteImportFailed Code = "SITE_IMPORT_FAILED"
	// CodeSiteLanguagesInvalid indicates a language set the site cannot take: a
	// malformed tag, more languages than the limit, or a default language that
	// is not one of the site's own (slice L, decision 15).
	CodeSiteLanguagesInvalid Code = "SITE_LANGUAGES_INVALID"
	// CodeSiteImportModeInvalid indicates an import request whose mode is
	// neither 'content' nor 'html' (migration 000145).
	CodeSiteImportModeInvalid Code = "SITE_IMPORT_MODE_INVALID"
	// CodeSiteBrandingInvalid indicates a branding set with a color that is
	// not "#rrggbb"/"#rrggbbaa" hex (migration 000144).
	CodeSiteBrandingInvalid Code = "SITE_BRANDING_INVALID"
	// CodeSiteFaviconInvalid indicates a favicon the product refuses: a
	// non-favicon extension or an unsafe filename (migration 000144).
	CodeSiteFaviconInvalid Code = "SITE_FAVICON_INVALID"
	// CodeSiteFaviconTooLarge indicates the uploaded favicon exceeded the
	// size cap (migration 000144).
	CodeSiteFaviconTooLarge Code = "SITE_FAVICON_TOO_LARGE"
	// CodeSiteFaviconNotFound indicates the site never set a favicon.
	CodeSiteFaviconNotFound Code = "SITE_FAVICON_NOT_FOUND"
	// CodeSiteStorageUnavailable indicates the deployment wired no object
	// storage — a canonical-file operation (favicon, AI document) has nowhere
	// to keep its bytes.
	CodeSiteStorageUnavailable Code = "SITE_STORAGE_UNAVAILABLE"
	// CodeSiteFontInvalid indicates a font operation the product refuses: a
	// non-font extension, a bad file signature, an unsafe family name or a
	// slot value that names no known family.
	CodeSiteFontInvalid Code = "SITE_FONT_INVALID"
	// CodeSiteFontTooLarge indicates one font file exceeded the per-file cap.
	CodeSiteFontTooLarge Code = "SITE_FONT_TOO_LARGE"
	// CodeSiteFontLimit indicates the site's font collection is full: too
	// many families, faces or stored bytes.
	CodeSiteFontLimit Code = "SITE_FONT_LIMIT"
	// CodeSiteFontNotFound indicates the requested font family does not
	// exist in the site's collection.
	CodeSiteFontNotFound Code = "SITE_FONT_NOT_FOUND"
	// CodeSiteFontSearchFailed indicates the open-font catalog could not be
	// read or answered with nothing usable.
	CodeSiteFontSearchFailed Code = "SITE_FONT_SEARCH_FAILED"
	// CodeSiteAIDocumentInvalid indicates an upload the AI-document policy
	// refuses: a non-whitelisted type or an unsafe filename (migration 000146).
	CodeSiteAIDocumentInvalid Code = "SITE_AI_DOCUMENT_INVALID"
	// CodeSiteAIDocumentTooLarge indicates the uploaded document exceeded
	// the size cap (migration 000146).
	CodeSiteAIDocumentTooLarge Code = "SITE_AI_DOCUMENT_TOO_LARGE"
	// CodeSiteAIDocumentLimitReached indicates the site already holds the
	// per-site maximum of AI documents (migration 000146).
	CodeSiteAIDocumentLimitReached Code = "SITE_AI_DOCUMENT_LIMIT_REACHED"
	// CodeSiteAIDocumentNotFound indicates the requested AI document does
	// not exist or belongs to another site (migration 000146).
	CodeSiteAIDocumentNotFound Code = "SITE_AI_DOCUMENT_NOT_FOUND"
	// CodeSiteAIDocumentStoreUnavailable indicates the AI-document storage
	// or the conversation-attachment path it copies through is not wired
	// (migration 000146).
	CodeSiteAIDocumentStoreUnavailable Code = "SITE_AI_DOCUMENT_STORE_UNAVAILABLE"

	// --- Site named forms (migration 000152) ----------------------------------

	// CodeSiteFormInvalid indicates a form's name, submit label or success text
	// is past its ceiling.
	CodeSiteFormInvalid Code = "SITE_FORM_INVALID"
	// CodeSiteFormSlugInvalid indicates a slug that is not a bare lowercase word
	// or a dashed pair of them — it names a page anchor and a forms.json key.
	CodeSiteFormSlugInvalid Code = "SITE_FORM_SLUG_INVALID"
	// CodeSiteFormSlugTaken indicates the site already holds a form under this
	// slug.
	CodeSiteFormSlugTaken Code = "SITE_FORM_SLUG_TAKEN"
	// CodeSiteFormNotFound indicates the requested form does not exist or
	// belongs to another site.
	CodeSiteFormNotFound Code = "SITE_FORM_NOT_FOUND"
	// CodeSiteFormLimitReached indicates the site already holds the per-site
	// maximum of forms.
	CodeSiteFormLimitReached Code = "SITE_FORM_LIMIT_REACHED"
	// CodeSiteFormFieldInvalid indicates a field the component could not render
	// or the automation could not read: an unknown type, a key that is not a bare
	// identifier, a duplicate or reserved key, a select without options.
	CodeSiteFormFieldInvalid Code = "SITE_FORM_FIELD_INVALID"
	// CodeSiteFormDestinationInvalid indicates a destination the service cannot
	// provision: an unknown kind, or an automation destination with no
	// automation named.
	CodeSiteFormDestinationInvalid Code = "SITE_FORM_DESTINATION_INVALID"
	// CodeSiteFormAutomationForbidden indicates the chosen automation does not
	// belong to the site's project — the form would post somewhere the site's
	// owner may not see.
	CodeSiteFormAutomationForbidden Code = "SITE_FORM_AUTOMATION_FORBIDDEN"
	// CodeSiteFormNodeInvalid indicates the chosen node is not an api_trigger of
	// the chosen automation, or the engine will not activate the graph around it.
	CodeSiteFormNodeInvalid Code = "SITE_FORM_NODE_INVALID"
	// CodeSiteFormNoDestination indicates a read that needs an intake the form
	// does not have yet: its runs, or a regenerated token.
	CodeSiteFormNoDestination Code = "SITE_FORM_NO_DESTINATION"
	// CodeSiteFormMainProtected indicates the site's primary form cannot be
	// deleted — the /leads endpoints are served from it, so it is re-pointed
	// instead.
	CodeSiteFormMainProtected Code = "SITE_FORM_MAIN_PROTECTED"

	// --- Site pages (slice 3) --------------------------------------------------

	// CodeSitePageRouteInvalid indicates a route that is not a relative path
	// of bare lowercase segments: traversal, doubled slashes, spaces, or
	// anything a URL or the file system would misread.
	CodeSitePageRouteInvalid Code = "SITE_PAGE_ROUTE_INVALID"
	// CodeSitePageExists indicates the workspace already answers the route —
	// a new page is refused rather than overwriting an existing one.
	CodeSitePageExists Code = "SITE_PAGE_EXISTS"
	// CodeSitePageNotFound indicates there is no 'pages' collection entry at
	// the given id — the chrome write refuses an orphan entry.
	CodeSitePageNotFound Code = "SITE_PAGE_NOT_FOUND"
	// CodeSitePageInvalid indicates a title, description or template the new
	// page could not carry.
	CodeSitePageInvalid Code = "SITE_PAGE_INVALID"
	// CodeSitePageSourceNotFound indicates there is no page file at the given
	// workspace path.
	CodeSitePageSourceNotFound Code = "SITE_PAGE_SOURCE_NOT_FOUND"
	// CodeSitePageSourceInvalid indicates a page source path or body the write
	// could not carry — an unsafe path, an unsupported extension, an empty body
	// or an entry that is not a JSON object.
	CodeSitePageSourceInvalid Code = "SITE_PAGE_SOURCE_INVALID"
	// CodeSitePageSourceTooLarge indicates a page source past the byte cap.
	CodeSitePageSourceTooLarge Code = "SITE_PAGE_SOURCE_TOO_LARGE"
	// CodeSitePageSourceKit indicates the kit's own generated markup is not
	// editable through the code view.
	CodeSitePageSourceKit Code = "SITE_PAGE_SOURCE_KIT"
	// CodeSitePageHomeProtected indicates the page answering the site's root
	// route: the danger zone removes any other page, never the home one.
	CodeSitePageHomeProtected Code = "SITE_PAGE_HOME_PROTECTED"

	// --- Project export errors -------------------------------------------------

	// CodeProjectExportNotFound indicates the requested project export does not exist.
	CodeProjectExportNotFound Code = "PROJECT_EXPORT_NOT_FOUND"
	// CodeProjectExportInProgress indicates an export is already queued or
	// running for the project, so a new one cannot be requested yet.
	CodeProjectExportInProgress Code = "PROJECT_EXPORT_IN_PROGRESS"
	// CodeProjectExportNotReady indicates the export has no downloadable file
	// (still running, or it failed).
	CodeProjectExportNotReady Code = "PROJECT_EXPORT_NOT_READY"
	// CodeProjectExportExpired indicates the export's file is past its
	// retention window and has been (or is about to be) removed.
	CodeProjectExportExpired Code = "PROJECT_EXPORT_EXPIRED"

	// --- Automation errors -----------------------------------------------------

	// CodeAutomationNotFound indicates the requested automation does not exist.
	CodeAutomationNotFound Code = "AUTOMATION_NOT_FOUND"
	// CodeAutomationNameInvalid indicates an empty or invalid automation name.
	CodeAutomationNameInvalid Code = "AUTOMATION_NAME_INVALID"
	// CodeAutomationNodeNotFound indicates the requested node does not exist.
	CodeAutomationNodeNotFound Code = "AUTOMATION_NODE_NOT_FOUND"
	// CodeAutomationNodeInvalidKind indicates the node kind is not trigger/condition/action.
	CodeAutomationNodeInvalidKind Code = "AUTOMATION_NODE_INVALID_KIND"
	// CodeAutomationNodeInvalidType indicates the node type is not recognized for its kind.
	CodeAutomationNodeInvalidType Code = "AUTOMATION_NODE_INVALID_TYPE"
	// CodeAutomationNodeConfigInvalid indicates the node's config failed validation.
	CodeAutomationNodeConfigInvalid Code = "AUTOMATION_NODE_CONFIG_INVALID"
	// CodeAutomationNodeCrossProject indicates the node config references an entity outside the automation's project.
	CodeAutomationNodeCrossProject Code = "AUTOMATION_NODE_CROSS_PROJECT"
	// CodeAutomationBlockDisabled indicates the superadmin switched the block off in the automation block registry.
	CodeAutomationBlockDisabled Code = "AUTOMATION_BLOCK_DISABLED"
	// CodeAutomationEdgeNotFound indicates the requested edge does not exist.
	CodeAutomationEdgeNotFound Code = "AUTOMATION_EDGE_NOT_FOUND"
	// CodeAutomationRunNotFound indicates the requested run does not exist.
	CodeAutomationRunNotFound Code = "AUTOMATION_RUN_NOT_FOUND"
	// CodeAutomationEdgeSelfLoop indicates an attempt to link a node to itself.
	CodeAutomationEdgeSelfLoop Code = "AUTOMATION_EDGE_SELF_LOOP"
	// CodeAutomationEdgeCrossAutomation indicates source and target nodes belong to different automations.
	CodeAutomationEdgeCrossAutomation Code = "AUTOMATION_EDGE_CROSS_AUTOMATION"
	// CodeAutomationEdgeCycle indicates the edge would create a cycle in the graph.
	CodeAutomationEdgeCycle Code = "AUTOMATION_EDGE_CYCLE"
	// CodeAutomationEdgeIntoTrigger indicates an edge would target a trigger node.
	CodeAutomationEdgeIntoTrigger Code = "AUTOMATION_EDGE_INTO_TRIGGER"
	// CodeAutomationEdgeDuplicate indicates the edge already exists.
	CodeAutomationEdgeDuplicate Code = "AUTOMATION_EDGE_DUPLICATE"
	// CodeAutomationEdgeRequiresTargetTask indicates a task-less trigger (no
	// target_task_id) would reach a node that needs a task to run.
	CodeAutomationEdgeRequiresTargetTask Code = "AUTOMATION_EDGE_REQUIRES_TARGET_TASK"
	// CodeAutomationEdgeHandleRequired indicates an edge from a condition node is missing its branch handle.
	CodeAutomationEdgeHandleRequired Code = "AUTOMATION_EDGE_HANDLE_REQUIRED"
	// CodeAutomationEdgeHandleNotAllowed indicates an edge from a trigger/action node specified a branch handle.
	CodeAutomationEdgeHandleNotAllowed Code = "AUTOMATION_EDGE_HANDLE_NOT_ALLOWED"
	// CodeAutomationActivateNoTrigger indicates the automation has no trigger node.
	CodeAutomationActivateNoTrigger Code = "AUTOMATION_ACTIVATE_NO_TRIGGER"
	// CodeAutomationActivateNoAction indicates the automation has no action node, so activating it would never do anything.
	CodeAutomationActivateNoAction Code = "AUTOMATION_ACTIVATE_NO_ACTION"
	// CodeAutomationWebhookTokenInvalid indicates a webhook trigger POST presented a missing, wrong, or revoked token.
	CodeAutomationWebhookTokenInvalid Code = "AUTOMATION_WEBHOOK_TOKEN_INVALID"
	// CodeAutomationUpdateTaskSelfParent indicates an update_task node would set the triggered task as its own parent.
	CodeAutomationUpdateTaskSelfParent Code = "AUTOMATION_UPDATE_TASK_SELF_PARENT"
	// CodeAutomationInputInvalid indicates an external activation's body broke the
	// trigger node's declared field contract, so nothing was started.
	CodeAutomationInputInvalid Code = "AUTOMATION_INPUT_INVALID"
	// CodeAutomationInactive indicates a run was requested of an automation that is
	// not active.
	CodeAutomationInactive Code = "AUTOMATION_NOT_ACTIVE"
	// CodeAutomationNoAPITrigger indicates an authenticated run was requested of an
	// automation that has no webhook trigger to run.
	CodeAutomationNoAPITrigger Code = "AUTOMATION_NO_API_TRIGGER"
	// CodeAutomationAmbiguousAPITrigger indicates the automation has several webhook
	// triggers and the request did not say which to run.
	CodeAutomationAmbiguousAPITrigger Code = "AUTOMATION_AMBIGUOUS_API_TRIGGER"

	// --- Document automation (docauto) errors ---------------------------------

	// CodeDocautoFormNotFound indicates the requested form or version does not exist in the project.
	CodeDocautoFormNotFound Code = "DOCAUTO_FORM_NOT_FOUND"
	// CodeDocautoDocumentNotFound indicates the requested parsed document does not exist.
	CodeDocautoDocumentNotFound Code = "DOCAUTO_DOCUMENT_NOT_FOUND"
	// CodeDocautoInvalidInput indicates malformed field/rule definitions, an unsupported output format or a bad template.
	CodeDocautoInvalidInput Code = "DOCAUTO_INVALID_INPUT"
	// CodeDocautoFormNameTaken indicates another form of the project already uses the name.
	CodeDocautoFormNameTaken Code = "DOCAUTO_FORM_NAME_TAKEN"
	// CodeDocautoTemplateMissing indicates a docx/xlsx form has no template to fill.
	CodeDocautoTemplateMissing Code = "DOCAUTO_TEMPLATE_MISSING"
	// CodeDocautoNotPublished indicates a block references a form with no published version.
	CodeDocautoNotPublished Code = "DOCAUTO_NOT_PUBLISHED"
	// CodeDocautoNoSourceFile indicates no scan could be found on the task.
	CodeDocautoNoSourceFile Code = "DOCAUTO_NO_SOURCE_FILE"
	// CodeDocautoBlockingIssues indicates the document still has blocking issues and was not approved.
	CodeDocautoBlockingIssues Code = "DOCAUTO_BLOCKING_ISSUES"
	// CodeDocautoOverrideReasonRequired indicates an approval of a document with blocking issues carried no reason.
	CodeDocautoOverrideReasonRequired Code = "DOCAUTO_OVERRIDE_REASON_REQUIRED"
	// CodeDocautoProviderNotConfigured indicates OCR or the extraction model has no credentials configured.
	CodeDocautoProviderNotConfigured Code = "DOCAUTO_PROVIDER_NOT_CONFIGURED"
	// CodeDocautoProviderFailed indicates a provider-side failure (bad key, quota, unreadable file).
	CodeDocautoProviderFailed Code = "DOCAUTO_PROVIDER_FAILED"
	// CodeDocautoNotFilled indicates verification was asked of a document that has no filled output yet.
	CodeDocautoNotFilled Code = "DOCAUTO_NOT_FILLED"
	// CodeDocautoMarkupStale indicates the editor's block or token no longer exists in the template.
	CodeDocautoMarkupStale Code = "DOCAUTO_MARKUP_STALE"
	// CodeDocautoTemplateNotMarked indicates the template has no place for some of the form's fields.
	CodeDocautoTemplateNotMarked Code = "DOCAUTO_TEMPLATE_NOT_MARKED"

	// CodeAnnotationNotFound indicates the requested page annotation does not exist.
	CodeAnnotationNotFound Code = "ANNOTATION_NOT_FOUND"
	// CodeAnnotationBodyEmpty indicates a comment/reply body was empty.
	CodeAnnotationBodyEmpty Code = "ANNOTATION_BODY_EMPTY"
	// CodeAnnotationAlreadyHasTask indicates CreateTaskFromAnnotation was called on an annotation that already has a linked task.
	CodeAnnotationAlreadyHasTask Code = "ANNOTATION_ALREADY_HAS_TASK"
	// CodeAnnotationTaskCreationInProgress indicates another (or a very recent) call has already claimed this annotation for task creation.
	CodeAnnotationTaskCreationInProgress Code = "ANNOTATION_TASK_CREATION_IN_PROGRESS"
	// CodeAnnotationScreenshotNotUploaded indicates GetScreenshotURL was called on an annotation with no screenshot attached.
	CodeAnnotationScreenshotNotUploaded Code = "ANNOTATION_SCREENSHOT_NOT_UPLOADED"
	// CodeAnnotationScreenshotMismatch indicates the referenced file isn't a screenshot the caller uploaded for this annotation.
	CodeAnnotationScreenshotMismatch Code = "ANNOTATION_SCREENSHOT_MISMATCH"
	// CodePortForwardNotFound indicates no port forward matches the requested host port for a project the caller belongs to.
	CodePortForwardNotFound Code = "PORT_FORWARD_NOT_FOUND"

	// CodeRoleNotFound indicates the requested role does not exist (in the addressed scope).
	CodeRoleNotFound Code = "ROLE_NOT_FOUND"
	// CodeRoleNameTaken indicates another role in the same scope already has the name.
	CodeRoleNameTaken Code = "ROLE_NAME_TAKEN"
	// CodeRoleNameInvalid indicates an empty or over-long role name.
	CodeRoleNameInvalid Code = "ROLE_NAME_INVALID"
	// CodeRolePolicyInvalid indicates the policy document is not a valid IAM
	// policy; the response carries the problems as issues (path + message).
	CodeRolePolicyInvalid Code = "ROLE_POLICY_INVALID"
	// CodeRoleIsSystem indicates an attempt to edit or delete a system role.
	CodeRoleIsSystem Code = "ROLE_IS_SYSTEM"
	// CodeRoleIsDefault indicates an attempt to delete the default role.
	CodeRoleIsDefault Code = "ROLE_IS_DEFAULT"
	// CodeRoleLastAdmin indicates the change would leave no platform-wide
	// full-access ("*" on "*") attachment.
	CodeRoleLastAdmin Code = "ROLE_LAST_FULL_ACCESS"
	// CodeRoleNotAttachable indicates a role id is unknown or cannot be
	// attached in the requested scope.
	CodeRoleNotAttachable Code = "ROLE_NOT_ATTACHABLE"
	// CodeRoleNoDefault indicates no platform role is marked as the default,
	// so a new account has no role to start with.
	CodeRoleNoDefault Code = "ROLE_NO_DEFAULT"
	// CodeRoleRequired indicates a request that adds a project member or an
	// agent to a project named no role (role_ids is empty).
	CodeRoleRequired Code = "ROLE_REQUIRED"

	// --- SQL data-connector errors (phase 5, tasks 5.1/5.2) -------------------

	// CodeSQLConnectionNotFound indicates the requested SQL connection does
	// not exist (or was already deleted).
	CodeSQLConnectionNotFound Code = "SQL_CONNECTION_NOT_FOUND"
	// CodeSQLConnectionNameTaken indicates another connection in the
	// workspace already uses the name. Names are unique case-insensitively.
	CodeSQLConnectionNameTaken Code = "SQL_CONNECTION_NAME_TAKEN"
	// CodeSQLConnectionInvalid indicates the connection settings are malformed:
	// an unknown engine or tls mode, an empty host, database or username, or
	// a port outside 1-65535.
	CodeSQLConnectionInvalid Code = "SQL_CONNECTION_INVALID"
	// CodeSQLConnectionPasswordUnreadable indicates the stored password cannot
	// be decrypted with the current ENCRYPTION_KEY — typically a key enabled
	// after the connection was saved. The admin has to enter it again.
	CodeSQLConnectionPasswordUnreadable Code = "SQL_CONNECTION_PASSWORD_UNREADABLE"
	// CodeSQLUnknownConnection indicates a binding request naming a
	// connection that does not exist.
	CodeSQLUnknownConnection Code = "SQL_UNKNOWN_CONNECTION"
	// CodeSQLQueryRejected indicates a statement the read-only guard refused:
	// a write, a DDL change, a second statement or an executable comment. The
	// message names what to remove.
	CodeSQLQueryRejected Code = "SQL_QUERY_REJECTED"
	// CodeSQLQueryFailed indicates a statement the guard accepted but the
	// database could not run — a syntax error, a missing table, a timeout.
	CodeSQLQueryFailed Code = "SQL_QUERY_FAILED"

	// --- 1C data-connector errors (phase 5, tasks 5.4/5.5) --------------------

	// CodeOnecConnectionNotFound indicates the requested 1C connection does
	// not exist, was already deleted, or is not bound to the calling agent.
	CodeOnecConnectionNotFound Code = "ONEC_CONNECTION_NOT_FOUND"
	// CodeOnecConnectionNameTaken indicates another connection in the
	// workspace already uses the name (case-insensitively).
	CodeOnecConnectionNameTaken Code = "ONEC_CONNECTION_NAME_TAKEN"
	// CodeOnecConnectionInvalid indicates the connection settings are
	// malformed: an empty name or username, or a URL that is not an http(s)
	// address with a host.
	CodeOnecConnectionInvalid Code = "ONEC_CONNECTION_INVALID"
	// CodeOnecConnectionPasswordUnreadable indicates the stored password
	// cannot be decrypted with the current ENCRYPTION_KEY; the admin has to
	// enter it again.
	CodeOnecConnectionPasswordUnreadable Code = "ONEC_CONNECTION_PASSWORD_UNREADABLE"
	// CodeOnecUnknownConnection indicates a binding request naming a
	// connection that does not exist.
	CodeOnecUnknownConnection Code = "ONEC_UNKNOWN_CONNECTION"
	// CodeOnecEntityUnknown indicates an entity set the publication's
	// $metadata does not list — a typo, or a table the configuration no
	// longer has.
	CodeOnecEntityUnknown Code = "ONEC_ENTITY_UNKNOWN"
	// CodeOnecRequestFailed indicates the publication accepted the request
	// and then failed it: a timeout, a 5xx, an unparsable answer.
	CodeOnecRequestFailed Code = "ONEC_REQUEST_FAILED"

	// --- Cloud-drive connector errors (drive feature, slice A) ----------------

	// CodeDriveConnectionNotFound indicates the requested drive connector or
	// member account does not exist (or was already deleted).
	CodeDriveConnectionNotFound Code = "DRIVE_CONNECTION_NOT_FOUND"
	// CodeDriveConnectionNameTaken indicates another drive connector in the
	// same scope uses the name. Names are unique case-insensitively.
	CodeDriveConnectionNameTaken Code = "DRIVE_CONNECTION_NAME_TAKEN"
	// CodeDriveConnectionInvalid indicates the connector or folder settings
	// are malformed: an unknown provider or credential kind, an empty name,
	// a folder path that is missing, too long or not addressed at all.
	CodeDriveConnectionInvalid Code = "DRIVE_CONNECTION_INVALID"
	// CodeDriveCredentialUnreadable indicates the stored credential cannot be
	// decrypted with the current ENCRYPTION_KEY; the token has to be entered
	// again.
	CodeDriveCredentialUnreadable Code = "DRIVE_CREDENTIAL_UNREADABLE"
	// CodeDriveAccessRevoked indicates the provider refused the stored
	// credential: it expired or the person revoked the application. The
	// account has to be reconnected.
	CodeDriveAccessRevoked Code = "DRIVE_ACCESS_REVOKED"
	// CodeDriveFolderNotFound indicates the folder is gone, was renamed, or
	// is not visible to the account the node reads with.
	CodeDriveFolderNotFound Code = "DRIVE_FOLDER_NOT_FOUND"
	// CodeDriveAccountNotOwned indicates the request names another member's
	// personal drive account, which a node may only be saved with by its
	// owner.
	CodeDriveAccountNotOwned Code = "DRIVE_ACCOUNT_NOT_OWNED"
	// CodeDriveOAuthNotConfigured indicates this deployment has no drive
	// OAuth application, so only pasted tokens can be connected.
	CodeDriveOAuthNotConfigured Code = "DRIVE_OAUTH_NOT_CONFIGURED"
	// CodeDriveOAuthStateInvalid indicates the consent callback carried a
	// state that is unsigned, expired or belongs to another application.
	CodeDriveOAuthStateInvalid Code = "DRIVE_OAUTH_STATE_INVALID"
	// CodeDriveNodePaused indicates the drive node is paused: its queue grew
	// past the cap or its access was revoked. It resumes from the retry
	// action.
	CodeDriveNodePaused Code = "DRIVE_NODE_PAUSED"

	// --- HTTP secret values (automation outbound credentials) ----------------

	// CodeHTTPSecretNotFound indicates the secret does not exist, was deleted,
	// or belongs to another project — all one answer, so the list cannot be
	// used to probe other projects for ids.
	CodeHTTPSecretNotFound Code = "HTTP_SECRET_NOT_FOUND"
	// CodeHTTPSecretNameTaken indicates another secret in the same scope
	// already uses the name. Names are unique case-insensitively.
	CodeHTTPSecretNameTaken Code = "HTTP_SECRET_NAME_TAKEN"
	// CodeHTTPSecretInvalid indicates an empty or oversized name or value.
	CodeHTTPSecretInvalid Code = "HTTP_SECRET_INVALID"
	// CodeHTTPSecretValueUnreadable indicates the stored value cannot be
	// decrypted with the current ENCRYPTION_KEY, so it has to be entered again.
	CodeHTTPSecretValueUnreadable Code = "HTTP_SECRET_VALUE_UNREADABLE"
	// CodeAutomationCredentialInConfig indicates an outbound node still keeps a
	// literal credential in the field that should hold a secret reference, so
	// activating it would publish the token to everyone who can read the
	// workflow. The fix is named by the message: store it, reference it.
	CodeAutomationCredentialInConfig Code = "AUTOMATION_CREDENTIAL_IN_CONFIG"
	// CodeAPICallNotFound indicates the outbound-call journal row does not
	// exist in this project (or belongs to another automation).
	CodeAPICallNotFound Code = "AUTOMATION_API_CALL_NOT_FOUND"
	// CodeAPICallResetRefused indicates the row was already sent: resetting it
	// would let the next run send the same call twice, which is the one thing
	// the ledger exists to prevent.
	CodeAPICallResetRefused Code = "AUTOMATION_API_CALL_RESET_REFUSED"

	// --- Project mail (team mailboxes) --------------------------------------
	//
	// A mailbox is other people's correspondence on the company's address, so the
	// screen has to say which of three very different problems stopped it: the row
	// is gone, a person has to redo something (a password, a tenant setting), or the
	// mail server is simply not answering. Statuses alone cannot tell those apart,
	// and 409 covers two of them.

	// CodeMailboxNotFound indicates the mailbox was deleted, never existed, or
	// belongs to another project — all one answer, so an id cannot be probed.
	CodeMailboxNotFound Code = "MAIL_MAILBOX_NOT_FOUND"
	// CodeMailThreadNotFound indicates the request is gone: deleted with its
	// mailbox, or merged away after the screen opened it.
	CodeMailThreadNotFound Code = "MAIL_THREAD_NOT_FOUND"
	// CodeMailMessageNotFound indicates the letter is not in this project's mail.
	CodeMailMessageNotFound Code = "MAIL_MESSAGE_NOT_FOUND"
	// CodeMailNotFound is the fallthrough for a mail row no screen holds an id for
	// on its own — a ledger entry, one part of a letter. It exists so a missing row
	// cannot reach the presenter's default, which would answer a 404-shaped fact
	// with a 500 and a scrubbed message.
	CodeMailNotFound Code = "MAIL_NOT_FOUND"
	// CodeMailAddressTaken indicates another mailbox in the same scope already
	// reads that address, which would mean two projects answering one inbox.
	CodeMailAddressTaken Code = "MAIL_ADDRESS_TAKEN"
	// CodeMailAuthFailed indicates the provider rejected the stored credential — a
	// wrong app password, an expired token, a locked account. A person has to enter
	// it again; the next attempt on its own will not fix it.
	CodeMailAuthFailed Code = "MAIL_AUTH_FAILED"
	// CodeMailUnreachable indicates the mail server did not answer: connection
	// refused, DNS failure, a timeout, the folder held by another session. Nothing
	// anyone changed is wrong, so the screen says "later" rather than "fix this".
	CodeMailUnreachable Code = "MAIL_UNREACHABLE"
	// CodeMailSendRefused indicates the tenant refuses to send from this mailbox at
	// all — a Microsoft 365 account with SMTP AUTH switched off, a mailbox over its
	// quota. Only an administrator can change it, and a retry says the same thing.
	CodeMailSendRefused Code = "MAIL_SEND_REFUSED"
	// CodeMailSendFailed indicates the provider would not mail this letter: it
	// refused the envelope or the session dropped partway. The ledger row keeps the
	// provider's own words.
	CodeMailSendFailed Code = "MAIL_SEND_FAILED"
	// CodeMailBodyUnavailable indicates the headers are stored but the body is not
	// there to be fetched: the letter was expunged, it is over the size cap, or the
	// server would not answer. The request itself is intact.
	CodeMailBodyUnavailable Code = "MAIL_BODY_UNAVAILABLE"
	// CodeMailStatusInvalid indicates the row's state does not allow the operation:
	// a mailbox status this build cannot hold, a send out of a read-only or frozen
	// mailbox, a triage move its machine has no such arrow for.
	CodeMailStatusInvalid Code = "MAIL_STATUS_INVALID"
	// CodeMailEncryptionRequired indicates the stored credential cannot be opened
	// with the current ENCRYPTION_KEY, so it has to be entered again. Distinct from
	// MAIL_AUTH_FAILED, where the key is fine and the provider is what said no.
	CodeMailEncryptionRequired Code = "MAIL_ENCRYPTION_REQUIRED"
	// CodeMailboxRevoked indicates the mailbox's access was revoked on purpose, and
	// its threads stay readable until someone reconnects it or deletes it.
	CodeMailboxRevoked Code = "MAIL_MAILBOX_REVOKED"
	// CodeMailOAuthNotConfigured indicates this installation has no application
	// registered for that provider, so the consent flow cannot be offered.
	CodeMailOAuthNotConfigured Code = "MAIL_OAUTH_NOT_CONFIGURED"
	// CodeMailOAuthStateInvalid indicates the consent callback carried a state that
	// is missing, malformed, expired or signed with another key.
	CodeMailOAuthStateInvalid Code = "MAIL_OAUTH_STATE_INVALID"
	// CodeMailDuplicateMessage indicates a letter this mailbox already holds under
	// another UID — the provider re-issued it into a second folder.
	CodeMailDuplicateMessage Code = "MAIL_MESSAGE_DUPLICATE"
	// CodeMailInvalid indicates a mailbox, request or letter field the caller sent
	// that this build refuses: an address with no domain, a generic profile with no
	// host, a folder list that is empty, a text past the cap.
	CodeMailInvalid Code = "MAIL_INVALID"
	// CodeMailTaskInProgress indicates a task is already being created from this
	// request — the caller's own retry included, which is the case the claim exists
	// for. The board may already hold the task with the link not yet written, so the
	// screen's answer is to wait and reread the request, never to click again.
	CodeMailTaskInProgress Code = "MAIL_TASK_IN_PROGRESS"
	// CodeFeedbackInvalidSettings indicates a rejected SMTP settings form:
	// an empty host, a port out of range or a malformed address.
	CodeFeedbackInvalidSettings Code = "FEEDBACK_INVALID_SETTINGS"
	// CodeFeedbackReportInvalid indicates a rejected error-report body.
	CodeFeedbackReportInvalid Code = "FEEDBACK_REPORT_INVALID"
	// CodeFeedbackRateLimited indicates one account sent too many error
	// reports inside the hourly window.
	CodeFeedbackRateLimited Code = "FEEDBACK_RATE_LIMITED"
	// CodeFeedbackNotConfigured indicates the installation has no working
	// SMTP delivery settings for error reports.
	CodeFeedbackNotConfigured Code = "FEEDBACK_NOT_CONFIGURED"
)

// Error carries a machine-readable Code alongside a human-readable Message.
// It implements the error interface so it can propagate through service layers
// and be detected by the transport presenter.
type Error struct {
	Code    Code
	Message string
	// Details carries structured, non-localized values a client needs to
	// render its own translated message (e.g. version numbers, entity
	// names) — Message itself is English prose and not localized, so a
	// client that wants a translated string for its own locale should
	// prefer interpolating Details into a local string rather than
	// displaying Message directly. Nil when the code has nothing structured
	// to add beyond Message.
	Details map[string]string
	// Issues lists the individual problems of a request whose body failed
	// validation (each located by a path). Nil for every other error.
	Issues []Issue
}

// Issue is one located validation problem, e.g. Path "statements[0].actions[1]".
type Issue struct {
	Path    string `json:"path"`
	Message string `json:"message"`
}

func (e *Error) Error() string { return e.Message }

// New returns a new *Error with the given code and message.
func New(code Code, message string) *Error {
	return &Error{Code: code, Message: message}
}

// NewWithDetails returns a new *Error carrying structured Details alongside
// the given code and message.
func NewWithDetails(code Code, message string, details map[string]string) *Error {
	return &Error{Code: code, Message: message, Details: details}
}

// NewWithIssues returns a new *Error carrying the individual validation
// problems alongside the given code and message.
func NewWithIssues(code Code, message string, issues []Issue) *Error {
	return &Error{Code: code, Message: message, Issues: issues}
}
