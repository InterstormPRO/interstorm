import type { TFunction } from "i18next";

/**
 * Machine-readable error codes returned by the API in error envelopes.
 * Switch on these values instead of HTTP status codes or message strings,
 * as messages are subject to change.
 */
export const ApiErrorCode = {
	// Authentication / token errors.
	InvalidCredentials: "AUTH_INVALID_CREDENTIALS",
	MissingToken: "AUTH_MISSING_TOKEN",
	TokenInvalid: "AUTH_TOKEN_INVALID",
	Unauthenticated: "AUTH_UNAUTHENTICATED",
	TooManyRequests: "TOO_MANY_REQUESTS",

	// Second factor / login restriction errors.
	MfaRequired: "AUTH_MFA_REQUIRED",
	MfaInvalidCode: "AUTH_MFA_INVALID_CODE",
	MfaSetupRequired: "AUTH_MFA_SETUP_REQUIRED",
	IpNotAllowed: "AUTH_IP_NOT_ALLOWED",
	MfaAlreadyEnabled: "MFA_ALREADY_ENABLED",
	MfaUnavailable: "MFA_UNAVAILABLE",
	PasskeyInvalid: "PASSKEY_INVALID",
	PasskeyLimit: "PASSKEY_LIMIT",
	InvalidCidr: "INVALID_CIDR",
	SelfLockout: "SELF_LOCKOUT",
	PasswordLoginDisabled: "AUTH_PASSWORD_LOGIN_DISABLED",
	SsoOnlyNoProvider: "SSO_ONLY_NO_PROVIDER",

	// Password / session gate errors.
	PasswordChangeRequired: "AUTH_PASSWORD_CHANGE_REQUIRED",

	// Role domain errors (platform and project roles alike).
	RoleNotFound: "ROLE_NOT_FOUND",
	RoleNameTaken: "ROLE_NAME_TAKEN",
	RoleNameInvalid: "ROLE_NAME_INVALID",
	RolePolicyInvalid: "ROLE_POLICY_INVALID",
	RoleIsSystem: "ROLE_IS_SYSTEM",
	RoleIsDefault: "ROLE_IS_DEFAULT",
	RoleLastFullAccess: "ROLE_LAST_FULL_ACCESS",
	RoleNotAttachable: "ROLE_NOT_ATTACHABLE",
	RoleNoDefault: "ROLE_NO_DEFAULT",
	RoleRequired: "ROLE_REQUIRED",

	// Service account domain errors.
	ServiceAccountNotFound: "SERVICE_ACCOUNT_NOT_FOUND",
	ServiceAccountNameInvalid: "SERVICE_ACCOUNT_NAME_INVALID",
	ServiceAccountDescriptionTooLong: "SERVICE_ACCOUNT_DESCRIPTION_TOO_LONG",

	// API key errors.
	APIKeyNameInvalid: "API_KEY_NAME_INVALID",
	APIKeyNameTooLong: "API_KEY_NAME_TOO_LONG",

	// Git integration errors.
	GitNotFound: "GIT_NOT_FOUND",
	GitAlreadyLinked: "GIT_ALREADY_LINKED",
	GitIdentityExists: "GIT_IDENTITY_EXISTS",
	GitIdentityRequired: "GIT_IDENTITY_REQUIRED",
	GitAccessNotGranted: "GIT_ACCESS_NOT_GRANTED",
	GitRepositoryNotVisible: "GIT_REPOSITORY_NOT_VISIBLE",
	GitNoIdentity: "GIT_NO_IDENTITY",
	GitSetupInvalid: "GIT_SETUP_INVALID",
	GitPublicURLRequired: "GIT_PUBLIC_URL_REQUIRED",
	GitProviderUnavailable: "GIT_PROVIDER_UNAVAILABLE",
	GitProviderRejected: "GIT_PROVIDER_REJECTED",
	GitDescriptionTooLong: "GIT_DESCRIPTION_TOO_LONG",

	// User domain errors.
	UserNotFound: "USER_NOT_FOUND",
	UsernameTaken: "USER_USERNAME_TAKEN",
	EmailTaken: "USER_EMAIL_TAKEN",
	InvalidCurrentPassword: "USER_INVALID_CURRENT_PASSWORD",
	PasswordSetTokenInvalid: "USER_PASSWORD_SET_TOKEN_INVALID",
	Forbidden: "FORBIDDEN",

	// Global role domain errors.

	// SSO provider errors.
	SSOProviderNotFound: "SSO_PROVIDER_NOT_FOUND",
	SSOProviderSlugTaken: "SSO_PROVIDER_SLUG_TAKEN",
	SSOProviderInvalid: "SSO_PROVIDER_INVALID",
	SSODiscoveryFailed: "SSO_DISCOVERY_FAILED",

	// Project domain errors.
	ProjectNotFound: "PROJECT_NOT_FOUND",
	ProjectNameTaken: "PROJECT_NAME_TAKEN",
	ProjectNameInvalid: "PROJECT_NAME_INVALID",
	ProjectPrefixTaken: "PROJECT_PREFIX_TAKEN",
	ProjectPrefixInvalid: "PROJECT_PREFIX_INVALID",
	ProjectSectionsInvalid: "PROJECT_SECTIONS_INVALID",
	ProjectMemberNotFound: "PROJECT_MEMBER_NOT_FOUND",
	ProjectMemberAlreadyAdded: "PROJECT_MEMBER_ALREADY_ADDED",
	// The caller holds the permission but is not an active member of the
	// project, and the action records a member identity (chat sessions,
	// conversations, assignees).
	ProjectMembershipRequired: "PROJECT_MEMBERSHIP_REQUIRED",

	// Task type domain errors.
	TaskTypeNotFound: "TASK_TYPE_NOT_FOUND",
	TaskTypeNameInvalid: "TASK_TYPE_NAME_INVALID",
	TaskTypeIsSystem: "TASK_TYPE_IS_SYSTEM",
	TaskTypeNameReserved: "TASK_TYPE_NAME_RESERVED",
	TaskTypeIsDefault: "TASK_TYPE_IS_DEFAULT",

	// Task status domain errors.
	TaskStatusNotFound: "TASK_STATUS_NOT_FOUND",
	TaskStatusNameInvalid: "TASK_STATUS_NAME_INVALID",
	TaskStatusCategoryInvalid: "TASK_STATUS_CATEGORY_INVALID",
	TaskStatusReorderInvalid: "TASK_STATUS_REORDER_INVALID",
	// Delete blocked because an automation node still references this status.
	TaskStatusInUseByAutomation: "TASK_STATUS_IN_USE_BY_AUTOMATION",
	TaskStatusIsDefault: "TASK_STATUS_IS_DEFAULT",

	// Task domain errors.
	TaskNotFound: "TASK_NOT_FOUND",
	TaskTitleInvalid: "TASK_TITLE_INVALID",

	// Task link domain errors.
	TaskLinkNotFound: "TASK_LINK_NOT_FOUND",
	TaskLinkSelf: "TASK_LINK_CANNOT_LINK_TO_SELF",
	TaskLinkAlreadyExists: "TASK_LINK_ALREADY_EXISTS",
	TaskLinkCrossProject: "TASK_LINK_CROSS_PROJECT",

	// Custom field domain errors.
	CustomFieldNotFound: "CUSTOM_FIELD_NOT_FOUND",
	CustomFieldKeyInvalid: "CUSTOM_FIELD_KEY_INVALID",
	CustomFieldKeyTaken: "CUSTOM_FIELD_KEY_TAKEN",
	CustomFieldTypeInvalid: "CUSTOM_FIELD_TYPE_INVALID",
	CustomFieldNameInvalid: "CUSTOM_FIELD_NAME_INVALID",

	// Sprint domain errors.
	SprintAlreadyComplete: "SPRINT_ALREADY_COMPLETE",

	// Board view domain errors.
	ViewIsLastView: "VIEW_IS_LAST_VIEW",
	ViewReorderInvalid: "VIEW_REORDER_INVALID",

	// Document domain errors.
	DocTitleInvalid: "DOC_TITLE_INVALID",
	DocFolderNameInvalid: "DOC_FOLDER_NAME_INVALID",
	DocFolderSelfParent: "DOC_FOLDER_SELF_PARENT",
	DocFolderCycle: "DOC_FOLDER_CYCLE",
	DocLocked: "DOC_LOCKED",

	// Annotation domain errors.
	AnnotationBodyEmpty: "ANNOTATION_BODY_EMPTY",
	AnnotationAlreadyHasTask: "ANNOTATION_ALREADY_HAS_TASK",
	AnnotationTaskCreationInProgress: "ANNOTATION_TASK_CREATION_IN_PROGRESS",

	// Attachment domain errors.
	AttachmentNotFound: "ATTACHMENT_NOT_FOUND",
	AttachmentInvalid: "ATTACHMENT_INVALID",
	// A file a person brings into a dialog (migration 000119). The composer
	// branches on all four: a blocked extension and an oversized file are
	// refused before the upload goes out, but the server is the authority, so
	// each answer still needs its own message.
	AttachmentTooLarge: "ATTACHMENT_TOO_LARGE",
	AttachmentTypeBlocked: "ATTACHMENT_TYPE_BLOCKED",
	AttachmentQuotaExceeded: "ATTACHMENT_QUOTA_EXCEEDED",
	AttachmentNotAuthor: "ATTACHMENT_NOT_AUTHOR",
	// The presigned path answered twice to the same completion, because the
	// browser retried a request whose response never arrived. The file is already
	// in the dialog, so the composer treats it as uploaded instead of showing an
	// error over a transfer that worked.
	AttachmentUploadNotPending: "ATTACHMENT_UPLOAD_NOT_PENDING",

	// GitHub integration errors.
	GitHubIntegrationNotFound: "GITHUB_INTEGRATION_NOT_FOUND",
	GitHubRepositoryNotFound: "GITHUB_REPOSITORY_NOT_FOUND",
	GitHubPRNotFound: "GITHUB_PR_NOT_FOUND",
	GitHubPRLinkNotFound: "GITHUB_PR_LINK_NOT_FOUND",
	GitHubPRAlreadyLinked: "GITHUB_PR_ALREADY_LINKED",
	GitHubInvalidToken: "GITHUB_INVALID_TOKEN",
	GitHubWebhookURLRequired: "GITHUB_WEBHOOK_URL_REQUIRED",
	GitHubRepoNotAccessible: "GITHUB_REPO_NOT_ACCESSIBLE",
	GitHubRepoAlreadyLinked: "GITHUB_REPO_ALREADY_LINKED",
	GitHubWebhookCreationFailed: "GITHUB_WEBHOOK_CREATION_FAILED",
	GitHubWebhookURLNotPublic: "GITHUB_WEBHOOK_URL_NOT_PUBLIC",
	GitHubBranchAlreadyLinked: "GITHUB_BRANCH_ALREADY_LINKED",
	GitHubTokenInsufficientPermissions: "GITHUB_TOKEN_INSUFFICIENT_PERMISSIONS",

	// Plugin domain errors.
	PluginNotFound: "PLUGIN_NOT_FOUND",
	PluginNameTaken: "PLUGIN_NAME_TAKEN",
	PluginAlreadyUpToDate: "PLUGIN_ALREADY_UP_TO_DATE",
	PluginDowngradeNotAllowed: "PLUGIN_DOWNGRADE_NOT_ALLOWED",
	PluginIncompatibleHostVersion: "PLUGIN_INCOMPATIBLE_HOST_VERSION",

	// Agent domain errors.
	// Sent from agent create/update when the requested handle is already
	// used by another agent (handles are unique, like a username). See
	// create-agent-dialog.tsx's createError.
	AgentHandleTaken: "AGENT_HANDLE_TAKEN",
	// Sent from agent create/update when default_environment_id/
	// default_folder_id no longer resolve (e.g. deleted between load and
	// submit) — see create-agent-dialog.tsx's createError and
	// agent-detail.tsx's OverviewTab.
	AgentDefaultEnvironmentInvalid: "AGENT_DEFAULT_ENVIRONMENT_INVALID",
	AgentDefaultFolderInvalid: "AGENT_DEFAULT_FOLDER_INVALID",
	// A provider_cli agent has no usable default environment, so a chat turn
	// can't start: see conversation-to-thread-messages.ts.
	AgentDefaultEnvironmentRequiredForCLIProvider:
		"AGENT_DEFAULT_ENVIRONMENT_REQUIRED_FOR_CLI_PROVIDER",
	// Sent from AddSkill when the skill name collides with one of Interstorm PRO's own
	// internal scaffolding names, or is malformed ("."/".."/contains a path
	// separator) — see agent-detail.tsx's AddSkillDialog.
	AgentSkillNameReserved: "AGENT_SKILL_NAME_RESERVED",
	AgentSkillNameInvalid: "AGENT_SKILL_NAME_INVALID",
	// Sent from AddSkill when the agent already has a skill attached from
	// the same catalog package — see agent-detail.tsx's SkillsTab catalog
	// checkboxes.
	AgentSkillAlreadyAttached: "AGENT_SKILL_ALREADY_ATTACHED",
	// Sent from the workspace skill catalog: an upload or Git import whose
	// SKILL.md is missing or malformed, or that is empty, too large, or
	// came from a source the API cannot read — see agent-detail.tsx's
	// SkillCatalogImportDialog and SkillCatalogUploadDialog.
	SkillPackageNotFound: "SKILL_PACKAGE_NOT_FOUND",
	SkillPackageManifestInvalid: "SKILL_PACKAGE_MANIFEST_INVALID",
	SkillPackageManifestMissing: "SKILL_PACKAGE_MANIFEST_MISSING",
	SkillPackageTooLarge: "SKILL_PACKAGE_TOO_LARGE",
	SkillPackageSourceUnsupported: "SKILL_PACKAGE_SOURCE_UNSUPPORTED",
	SkillPackageFetchFailed: "SKILL_PACKAGE_FETCH_FAILED",
	SkillPackageNameReserved: "SKILL_PACKAGE_NAME_RESERVED",
	SkillPackageEmpty: "SKILL_PACKAGE_EMPTY",
	// Still attached to at least one agent; deleting it needs an explicit
	// detach confirmation.
	SkillPackageInUse: "SKILL_PACKAGE_IN_USE",
	// Sent by the workspace knowledge-base API: a missing base or document,
	// a duplicate name, an upload the ingestion pipeline rejected, or a
	// deployment without kb-db configured (see admin settings' Knowledge
	// section and the agent settings' knowledge tab).
	KnowledgeNotFound: "KNOWLEDGE_NOT_FOUND",
	KnowledgeNameTaken: "KNOWLEDGE_NAME_TAKEN",
	KnowledgeDisabled: "KNOWLEDGE_DISABLED",
	KnowledgeDocumentDuplicate: "KNOWLEDGE_DOCUMENT_DUPLICATE",
	KnowledgeFileTooLarge: "KNOWLEDGE_FILE_TOO_LARGE",
	KnowledgeFileUnsupported: "KNOWLEDGE_FILE_UNSUPPORTED",
	KnowledgeFileEmpty: "KNOWLEDGE_FILE_EMPTY",
	// A web source (task 4.6): the page could not be fetched, or it is larger
	// than the fetcher accepts.
	KnowledgeSourceUnreachable: "KNOWLEDGE_SOURCE_UNREACHABLE",
	KnowledgeSourceTooLarge: "KNOWLEDGE_SOURCE_TOO_LARGE",
	// Sent by the workspace SQL data connectors: a missing connection, a
	// duplicate name, settings the API's domain refuses (an empty host,
	// database or username, a port outside 1-65535, an unknown engine), a
	// stored password that cannot be decrypted with the current key — the
	// admin has to type it again — or a binding naming a connection that no
	// longer exists (see admin settings' Connections section and the agent
	// settings' databases block).
	SqlConnectionNotFound: "SQL_CONNECTION_NOT_FOUND",
	SqlConnectionNameTaken: "SQL_CONNECTION_NAME_TAKEN",
	SqlConnectionInvalid: "SQL_CONNECTION_INVALID",
	SqlConnectionPasswordUnreadable: "SQL_CONNECTION_PASSWORD_UNREADABLE",
	SqlUnknownConnection: "SQL_UNKNOWN_CONNECTION",
	// Sent by the workspace 1C data connectors: a missing publication, a
	// duplicate name, settings the API's domain refuses (an empty name, a URL
	// that is not http(s), an empty user, a database label past its limit), a
	// stored password that cannot be decrypted with the current key — the
	// admin has to type it again — an entity set the publication's metadata
	// does not list, or a publication that did not answer at all (see admin
	// settings' Connections section and the agent settings' 1C block).
	OnecConnectionNotFound: "ONEC_CONNECTION_NOT_FOUND",
	OnecConnectionNameTaken: "ONEC_CONNECTION_NAME_TAKEN",
	OnecConnectionInvalid: "ONEC_CONNECTION_INVALID",
	OnecConnectionPasswordUnreadable: "ONEC_CONNECTION_PASSWORD_UNREADABLE",
	OnecUnknownConnection: "ONEC_UNKNOWN_CONNECTION",
	OnecEntityUnknown: "ONEC_ENTITY_UNKNOWN",
	OnecRequestFailed: "ONEC_REQUEST_FAILED",
	// Sent by the cloud-drive connectors: a missing connector, a duplicate
	// name, settings the domain refuses (an empty name, an unknown access
	// mode, a share link or a folder path past its limit), a stored
	// credential that cannot be decrypted with the current key (the admin
	// has to reconnect the account), a provider that revoked access, a
	// public link that names no folder, another member's personal account,
	// a consent flow this build has no application for, a callback whose
	// signed state expired or did not verify, or a node the drive service
	// paused because a file kept failing or its queue filled up (see admin
	// settings' Connections section and the automation builder's "Файлы из
	// папки" block).
	DriveConnectionNotFound: "DRIVE_CONNECTION_NOT_FOUND",
	DriveConnectionNameTaken: "DRIVE_CONNECTION_NAME_TAKEN",
	DriveConnectionInvalid: "DRIVE_CONNECTION_INVALID",
	DriveCredentialUnreadable: "DRIVE_CREDENTIAL_UNREADABLE",
	DriveAccessRevoked: "DRIVE_ACCESS_REVOKED",
	DriveFolderNotFound: "DRIVE_FOLDER_NOT_FOUND",
	DriveAccountNotOwned: "DRIVE_ACCOUNT_NOT_OWNED",
	DriveOAuthNotConfigured: "DRIVE_OAUTH_NOT_CONFIGURED",
	DriveOAuthStateInvalid: "DRIVE_OAUTH_STATE_INVALID",
	DriveNodePaused: "DRIVE_NODE_PAUSED",
	// Sent by the HTTP secrets store (migration 000121): a missing secret, a
	// duplicate name in the same scope, settings the domain refuses (an empty
	// name, a name or value past its limit), or a stored value that cannot be
	// decrypted with the current key — the value has to be typed again (see
	// admin settings' Connections section and the automation builder's secret
	// picker).
	HTTPSecretNotFound: "HTTP_SECRET_NOT_FOUND",
	HTTPSecretNameTaken: "HTTP_SECRET_NAME_TAKEN",
	HTTPSecretInvalid: "HTTP_SECRET_INVALID",
	HTTPSecretValueUnreadable: "HTTP_SECRET_VALUE_UNREADABLE",
	// Sent when activating an outbound node whose config still holds a literal
	// credential instead of a `secret:<uuid>` reference. The workflow is readable
	// by everyone in the project, so the token has to move into the secrets store
	// first — see the automation builder's "перенести в секрет" action.
	AutomationCredentialInConfig: "AUTOMATION_CREDENTIAL_IN_CONFIG",
	// Sent by the outbound-call journal: a row that does not exist in this
	// project (or belongs to another automation), or a reset refused because the
	// call was already sent — resetting it would let the next run send twice.
	APICallNotFound: "AUTOMATION_API_CALL_NOT_FOUND",
	APICallResetRefused: "AUTOMATION_API_CALL_RESET_REFUSED",
	// Sent by an external activation (the webhook and the builder's Run button)
	// whose body broke the trigger node's declared field contract, so no run was
	// started; and by a run request against an automation that cannot serve it —
	// not active, no webhook trigger, or several triggers and no node_id saying
	// which. See the run dialog in the automation builder.
	AutomationInputInvalid: "AUTOMATION_INPUT_INVALID",
	AutomationNotActive: "AUTOMATION_NOT_ACTIVE",
	AutomationNoAPITrigger: "AUTOMATION_NO_API_TRIGGER",
	AutomationAmbiguousAPITrigger: "AUTOMATION_AMBIGUOUS_API_TRIGGER",
	// Sent from AddEnvVar when the key is already set on this agent, or
	// collides with a name reserved for the sandbox itself — see
	// agent-detail.tsx's AddEnvVarDialog.
	AgentEnvVarKeyTaken: "AGENT_ENV_VAR_KEY_TAKEN",
	AgentEnvVarKeyReserved: "AGENT_ENV_VAR_KEY_RESERVED",
	// Sent when granting access to a member who already holds a grant for
	// this agent (usually a stale member picker) — see agent-detail.tsx's
	// AccessTab.
	AgentAccessGrantExists: "AGENT_ACCESS_GRANT_EXISTS",
	// Sent instead of dispatching a new chat turn when the agent is already
	// at parallelism_limit running conversations and the request didn't opt
	// into on_busy: "queue" | "force" — error_details carries "running"/
	// "limit" (see getApiErrorDetails). See agent-busy-dialog.tsx.
	AgentParallelismLimitReached: "AGENT_PARALLELISM_LIMIT_REACHED",
	// Sent instead of dispatching a new chat turn when another conversation
	// — from any agent, not just this one — is already running in the same
	// environment folder (an explicit environment/folder override, or two
	// agents sharing one default environment, can both cross agent
	// boundaries the parallelism_limit check above never sees). Carries
	// error_details.environment_id. See agent-busy-dialog.tsx — same
	// on_busy=queue|force retry as AgentParallelismLimitReached, just a
	// different reason for being busy.
	AgentEnvironmentFolderBusy: "AGENT_ENVIRONMENT_FOLDER_BUSY",
	// Returned from create/update agent when parallelism_limit > 1 is
	// requested for an agent that can't safely run more than one
	// conversation at once (an ACP-type agent, or one attached to a shared
	// default_environment_id) — see agent-detail.tsx's requiresSerialDispatch,
	// which keeps the field disabled in that case so this should be
	// unreachable from the UI in practice.
	AgentParallelismLimitUnsupported: "AGENT_PARALLELISM_LIMIT_UNSUPPORTED",
	// Returned when on_busy is set to anything other than "", "queue", or
	// "force" — should be unreachable from the UI in practice, since
	// agent-busy-dialog.tsx/useAgentBusyPrompt only ever sends one of those
	// three values.
	AgentOnBusyInvalid: "AGENT_ON_BUSY_INVALID",
	// Sent from POST .../memories when the content is empty or over 4000
	// characters, or from a delete whose memory belongs to another agent —
	// see agent-detail.tsx's MemoryTab.
	AgentMemoryContentInvalid: "AGENT_MEMORY_CONTENT_INVALID",
	AgentMemoryNotFound: "AGENT_MEMORY_NOT_FOUND",
	// Sent from the memory-files routes (migration 000141). The dialog branches
	// on count-exceeded and the two attachment-domain codes (too-large, type-
	// blocked) that the same handler reuses for the upload policy.
	AgentMemoryFileNotFound: "AGENT_MEMORY_FILE_NOT_FOUND",
	AgentMemoryFileCountExceeded: "AGENT_MEMORY_FILE_COUNT_EXCEEDED",
	AgentMemoryFilesUnsupported: "AGENT_MEMORY_FILES_UNSUPPORTED",
	// Sent from POST .../conversations/{id}/regenerate when there is no finished
	// turn to replay — the dialog is still running/queued, or it never held a
	// user_message. Distinct from AgentConversationBusy on purpose: the remedy
	// differs (wait or stop it, rather than queue behind it). See
	// use-regenerate-turn.ts and thread.tsx's regenerate action.
	AgentConversationNotRegenerable: "AGENT_CONVERSATION_NOT_REGENERABLE",
	// Sent instead of dispatching a chat turn when the agent itself is
	// access_mode=restricted and the caller holds no grant for it. See
	// conversation-to-thread-messages.ts's chatSessionAccessDeniedKey.
	// Environment domain errors (static environments — see
	// docs/ai-agent/environment-management.md).
	// Sent instead of dispatching a chat turn when the environment the
	// conversation would attach to (explicit override, or the agent's own
	// DefaultEnvironmentID) is access_mode=restricted and the caller holds
	// no grant for it — a separate resource from the agent above, so a
	// separate code/remedy ("ask for environment access", not agent
	// access). See conversation-to-thread-messages.ts's
	// chatSessionAccessDeniedKey.
	EnvironmentNameInvalid: "ENVIRONMENT_NAME_INVALID",
	// Project export errors — see export-api.ts and ExportSettings.tsx.
	ProjectExportNotFound: "PROJECT_EXPORT_NOT_FOUND",
	// Sent from POST /exports when one is already queued/running.
	ProjectExportInProgress: "PROJECT_EXPORT_IN_PROGRESS",
	ProjectExportNotReady: "PROJECT_EXPORT_NOT_READY",
	ProjectExportExpired: "PROJECT_EXPORT_EXPIRED",

	// Sent from start/stop/restart when the environment is already
	// mid-transition — see environment-detail.tsx's header actions and
	// RestartEnvironmentDialog, and environment-connect.tsx's
	// WebAppConnectTab.
	EnvironmentBusy: "ENVIRONMENT_BUSY",
	EnvironmentCPULimitInvalid: "ENVIRONMENT_CPU_LIMIT_INVALID",
	EnvironmentMemoryLimitInvalid: "ENVIRONMENT_MEMORY_LIMIT_INVALID",
	// Sent from AddFolder — see folder-create-dialog.tsx.
	EnvironmentFolderPathTaken: "ENVIRONMENT_FOLDER_PATH_TAKEN",
	EnvironmentFolderPathInvalid: "ENVIRONMENT_FOLDER_PATH_INVALID",
	// Sent from AddSSHKey — see environment-connect.tsx's AddSSHKeyDialog.
	EnvironmentSSHKeyInvalid: "ENVIRONMENT_SSH_KEY_INVALID",
	EnvironmentSSHKeyFingerprintTaken: "ENVIRONMENT_SSH_KEY_FINGERPRINT_TAKEN",
	// Sent from AddPortForward — see environment-detail.tsx's
	// AddPortForwardDialog.
	EnvironmentPortForwardContainerPortInvalid:
		"ENVIRONMENT_PORT_FORWARD_CONTAINER_PORT_INVALID",
	EnvironmentPortForwardContainerPortTaken:
		"ENVIRONMENT_PORT_FORWARD_CONTAINER_PORT_TAKEN",
	// Sent when granting access to a member who already holds a grant for
	// this environment (usually a stale member picker) — see
	// environment-detail.tsx's AccessTab.
	EnvironmentAccessGrantExists: "ENVIRONMENT_ACCESS_GRANT_EXISTS",

	// Site domain errors — see components/projects/sites/* and site-api.ts
	// (the Sites section, migration 000132_sites.sql).
	// The project's sites module is switched off: only a super admin turns it
	// on (projects.sites_enabled, migration 000155), and every project sites
	// route refuses until then. Published sites and their form intake keep
	// running, so this is "the editor is closed", not "you lack rights".
	SiteModuleDisabled: "SITE_MODULE_DISABLED",
	SiteNotFound: "SITE_NOT_FOUND",
	SiteSlugTaken: "SITE_SLUG_TAKEN",
	SiteNameInvalid: "SITE_NAME_INVALID",
	SiteSlugInvalid: "SITE_SLUG_INVALID",
	// The chosen Astro starter is not in the supported set.
	StarterUnsupported: "STARTER_UNSUPPORTED",
	// An operation that needs a scaffolded workspace (publish, content
	// editing) targeted a site that is still creating or ended in error.
	SiteNotReady: "SITE_NOT_READY",
	// A provisioning retry was requested for a site that did not end in error.
	SiteNotRetryable: "SITE_NOT_RETRYABLE",
	// Content pipeline (slice B) — see components/projects/sites/* content
	// tab and site-api.ts.
	// The site has no content collection with this name (the schema dump is
	// the source of truth).
	ContentCollectionNotFound: "CONTENT_COLLECTION_NOT_FOUND",
	// The content entry path is empty, absolute, traverses out of the
	// collection or carries an unknown extension.
	ContentPathInvalid: "CONTENT_PATH_INVALID",
	// The content entry failed the collection's schema validation.
	ContentEntryInvalid: "CONTENT_ENTRY_INVALID",
	// The content operation failed inside the site's environment.
	ContentExecFailed: "CONTENT_EXEC_FAILED",
	// The site's astro dev server did not come up inside its environment
	// (the site studio's preview — growth-plan slice J, use-site-preview.ts).
	PreviewFailed: "PREVIEW_FAILED",
	// Image library (slice J) — see components/projects/sites/site-images-panel.tsx.
	// The image name or content was refused by the library (a bare filename
	// with a whitelisted extension, or decodable content).
	SiteImageInvalid: "SITE_IMAGE_INVALID",
	// The uploaded site image exceeded the library's size cap.
	SiteImageTooLarge: "SITE_IMAGE_TOO_LARGE",
	// The site image library holds no such image.
	SiteImageNotFound: "SITE_IMAGE_NOT_FOUND",
	// The image metadata patch failed its shape validation (alt/focalPoint/crop).
	SiteImageMetadataInvalid: "SITE_IMAGE_METADATA_INVALID",
	// The operation needs a Git repository linked to the site: the agent
	// workspace commit (slice K) pushes the site's workspace to it.
	SiteNoRepository: "SITE_NO_REPOSITORY",
	// Import by URL (slice L) — see components/projects/sites/site-import-panel.tsx.
	// The source is not a public http(s) URL with a host.
	SiteImportURLInvalid: "SITE_IMPORT_URL_INVALID",
	// The source could not be read: refused, timed out, non-2xx or oversized.
	SiteImportUnreachable: "SITE_IMPORT_UNREACHABLE",
	// The source announces no importable pages, so there is no tree to pick.
	SiteImportNothingDiscovered: "SITE_IMPORT_NOTHING_DISCOVERED",
	// The source's robots.txt disallows importing the selected pages.
	SiteImportRobotsBlocked: "SITE_IMPORT_ROBOTS_BLOCKED",
	// The selection is empty, off the source site or over the per-pass limit.
	SiteImportPagesInvalid: "SITE_IMPORT_PAGES_INVALID",
	// The requested import ledger row does not exist for this site.
	SiteImportNotFound: "SITE_IMPORT_NOT_FOUND",
	// The site already has an import awaiting or mid-pass — poll that row.
	SiteImportInProgress: "SITE_IMPORT_IN_PROGRESS",
	// The import pass failed to write the selection at all.
	SiteImportFailed: "SITE_IMPORT_FAILED",
	// Languages (slice L) — see components/projects/sites/site-languages-panel.tsx.
	// A language tag outside the BCP 47 shape, a repeated tag, more than
	// SITE_MAX_LOCALES of them, or a default language that is not among them.
	SiteLanguagesInvalid: "SITE_LANGUAGES_INVALID",
	// Import mode (content vs html) — see site-import-panel.tsx.
	SiteImportModeInvalid: "SITE_IMPORT_MODE_INVALID",
	// Branding (theme colors, favicon, proposal) — see
	// components/projects/sites/site-branding-panel.tsx.
	SiteBrandingInvalid: "SITE_BRANDING_INVALID",
	SiteFaviconInvalid: "SITE_FAVICON_INVALID",
	SiteFaviconTooLarge: "SITE_FAVICON_TOO_LARGE",
	SiteFaviconNotFound: "SITE_FAVICON_NOT_FOUND",
	// The deployment has no object storage wired for site files — 503.
	SiteStorageUnavailable: "SITE_STORAGE_UNAVAILABLE",
	// Site fonts (the branding panel's typography section) — a rejected
	// package/family, a cap, a vanished family or an unreachable catalog.
	SiteFontInvalid: "SITE_FONT_INVALID",
	SiteFontTooLarge: "SITE_FONT_TOO_LARGE",
	SiteFontLimit: "SITE_FONT_LIMIT",
	SiteFontNotFound: "SITE_FONT_NOT_FOUND",
	SiteFontSearchFailed: "SITE_FONT_SEARCH_FAILED",
	// AI documents (the agent's material library) — see
	// components/projects/sites/site-ai-files-panel.tsx.
	SiteAIDocumentInvalid: "SITE_AI_DOCUMENT_INVALID",
	SiteAIDocumentTooLarge: "SITE_AI_DOCUMENT_TOO_LARGE",
	SiteAIDocumentLimitReached: "SITE_AI_DOCUMENT_LIMIT_REACHED",
	SiteAIDocumentNotFound: "SITE_AI_DOCUMENT_NOT_FOUND",
	SiteAIDocumentStoreUnavailable: "SITE_AI_DOCUMENT_STORE_UNAVAILABLE",
	// Publish pipeline (slice C) — see components/projects/sites/* deploy
	// section and site-api.ts.
	// The requested publish target does not exist or is not visible here.
	PublishTargetNotFound: "PUBLISH_TARGET_NOT_FOUND",
	// A publish target with this name already exists.
	PublishTargetNameTaken: "PUBLISH_TARGET_NAME_TAKEN",
	// The publish target name is empty or too long.
	PublishTargetNameInvalid: "PUBLISH_TARGET_NAME_INVALID",
	// The publish target kind is neither 'ssh' nor 'http'.
	PublishTargetKindInvalid: "PUBLISH_TARGET_KIND_INVALID",
	// The publish target config is incomplete or invalid for its kind.
	PublishTargetConfigInvalid: "PUBLISH_TARGET_CONFIG_INVALID",
	// The requested deploy ledger row does not exist.
	DeployNotFound: "DEPLOY_NOT_FOUND",
	// Only a successful deploy with a commit can be rolled back to — 409.
	DeployNotRollbackable: "DEPLOY_NOT_ROLLBACKABLE",
	// The publish pass failed — a failed astro build or a refused/failed
	// ship to the target.
	PublishFailed: "PUBLISH_FAILED",
	// The publish request carried no target.
	PublishTargetRequired: "PUBLISH_TARGET_REQUIRED",

	// Leads (slice D) — see components/projects/sites/site-leads-panel.tsx
	// and site-api.ts. The lead intake could not be provisioned because the
	// automation/task collaborators are not wired (503).
	SiteLeadsUnavailable: "SITE_LEADS_UNAVAILABLE",
	// The caller is not a member of the project the site's leads would be
	// routed into (slice H) — 403.
	LeadRoutingTargetForbidden: "LEAD_ROUTING_TARGET_FORBIDDEN",
	// The lead routing's default assignee is not a member of the routing's
	// target project (slice H) — 422.
	LeadAssigneeInvalid: "LEAD_ASSIGNEE_INVALID",
	// The lead task's type is not one the receiving project owns (000156) — 422.
	LeadTaskTypeInvalid: "LEAD_TASK_TYPE_INVALID",
	// The lead task's due offset is outside 0..365 days (000156) — 422.
	LeadDueDaysInvalid: "LEAD_DUE_DAYS_INVALID",
	// The lead notification list is not up to 10 valid addresses (000156) — 422.
	LeadNotifyEmailsInvalid: "LEAD_NOTIFY_EMAILS_INVALID",
	// A lead notification needs a sendable mailbox in the receiving project
	// (000156) — 422.
	LeadNotifyMailboxMissing: "LEAD_NOTIFY_MAILBOX_MISSING",

	// Named forms (migration 000152) — see components/projects/sites/
	// site-leads-panel.tsx and site-api.ts.
	// A form's name, submit label or success text is past its ceiling — 400.
	SiteFormInvalid: "SITE_FORM_INVALID",
	// A slug that is not a bare lowercase word or a dashed pair of them — 400.
	SiteFormSlugInvalid: "SITE_FORM_SLUG_INVALID",
	// The site already holds a form under this slug — 409.
	SiteFormSlugTaken: "SITE_FORM_SLUG_TAKEN",
	// The requested form does not exist or belongs to another site — 404.
	SiteFormNotFound: "SITE_FORM_NOT_FOUND",
	// The site already holds the per-site maximum of forms — 409.
	SiteFormLimitReached: "SITE_FORM_LIMIT_REACHED",
	// A field the component could not render or the automation could not read —
	// 422.
	SiteFormFieldInvalid: "SITE_FORM_FIELD_INVALID",
	// A destination the service cannot provision — 400.
	SiteFormDestinationInvalid: "SITE_FORM_DESTINATION_INVALID",
	// The chosen automation does not belong to the site's project — 403.
	SiteFormAutomationForbidden: "SITE_FORM_AUTOMATION_FORBIDDEN",
	// The chosen node is not an api_trigger of the chosen automation — 422.
	SiteFormNodeInvalid: "SITE_FORM_NODE_INVALID",
	// A read that needs an intake the form does not have yet — 409.
	SiteFormNoDestination: "SITE_FORM_NO_DESTINATION",
	// The site's primary form cannot be deleted — 409.
	SiteFormMainProtected: "SITE_FORM_MAIN_PROTECTED",

	// Pages (slice 3) — see components/projects/sites/site-pages-panel.tsx
	// and site-api.ts.
	// A route that is not a relative path of bare lowercase segments — 400.
	SitePageRouteInvalid: "SITE_PAGE_ROUTE_INVALID",
	// The workspace already answers the route — 409.
	SitePageExists: "SITE_PAGE_EXISTS",
	// There is no pages entry at the given id — 404.
	SitePageNotFound: "SITE_PAGE_NOT_FOUND",
	// A title, description or template the new page could not carry — 400.
	SitePageInvalid: "SITE_PAGE_INVALID",
	// The page file the code view asked for is not in the workspace — 404.
	SitePageSourceNotFound: "SITE_PAGE_SOURCE_NOT_FOUND",
	// The source text or path the code view sent was refused — 400.
	SitePageSourceInvalid: "SITE_PAGE_SOURCE_INVALID",
	// The source file is over the 256 KB cap — 413.
	SitePageSourceTooLarge: "SITE_PAGE_SOURCE_TOO_LARGE",
	// The file belongs to the site kit and is edited through its entries — 400.
	SitePageSourceKit: "SITE_PAGE_SOURCE_KIT",
	// The page answering the site's root cannot be deleted — 409.
	SitePageHomeProtected: "SITE_PAGE_HOME_PROTECTED",

	// Hosting and domain (slice F) — see components/projects/sites/
	// site-hosting-panel.tsx and site-api.ts.
	// The hosting mode is neither 'interstorm' nor 'external'.
	SiteHostingModeInvalid: "SITE_HOSTING_MODE_INVALID",
	// The domain (or public URL) failed the shape validation.
	SiteDomainInvalid: "SITE_DOMAIN_INVALID",
	SitePublicURLInvalid: "SITE_PUBLIC_URL_INVALID",
	// The built-in hosting is not configured on this instance
	// (INTERSTORM_SITES_BASE_DOMAIN unset or PUBLIC_URL is an IP) — 503.
	SiteHostingUnavailable: "SITE_HOSTING_UNAVAILABLE",
	// The connect-domain wizard only serves built-in hosted sites — an
	// 'external' one is refused with 409.
	SiteDomainConnectUnsupported: "SITE_DOMAIN_CONNECT_UNSUPPORTED",
	// The SSH web-server wizard's client is not wired — 503.
	SshWebServerUnavailable: "SSH_WEB_SERVER_UNAVAILABLE",
	// No supported web server (caddy/nginx/apache) on the target — 422.
	SshWebServerUndetected: "SSH_WEB_SERVER_UNDETECTED",
	// The target's web server refused the new config or the run failed —
	// 502.
	SshWebServerSetupFailed: "SSH_WEB_SERVER_SETUP_FAILED",

	// Meeting domain errors — see components/projects/meetings/* and
	// meeting-providers-api.ts.
	MeetingNotFound: "MEETING_NOT_FOUND",
	MeetingInvalid: "MEETING_INVALID",
	MeetingEnded: "MEETING_ENDED",
	MeetingNotLive: "MEETING_NOT_LIVE",
	MeetingOrganizerRequired: "MEETING_ORGANIZER_REQUIRED",
	// Starting a recording while nobody is in the room would capture silence
	// that still gets transcribed and summarized.
	MeetingNoParticipant: "MEETING_NO_PARTICIPANT",
	MeetingInviteNotFound: "MEETING_INVITE_NOT_FOUND",
	MeetingInviteInvalid: "MEETING_INVITE_INVALID",
	// Every simultaneous-connection seat of a shared guest link is taken; a
	// seat frees up when a guest leaves. See the guest page's join form.
	MeetingInviteExhausted: "MEETING_INVITE_EXHAUSTED",
	// A protocol generation for this meeting is already queued or running.
	MeetingProtocolBusy: "MEETING_PROTOCOL_BUSY",
	MeetingProtocolNotReady: "MEETING_PROTOCOL_NOT_READY",
	MeetingProtocolTemplateNotFound: "MEETING_PROTOCOL_TEMPLATE_NOT_FOUND",
	MeetingProtocolTemplateNameTaken: "MEETING_PROTOCOL_TEMPLATE_NAME_TAKEN",
	// Neither the admin settings nor the environment supply a usable
	// transcription/protocol provider — see the admin meetings section.
	MeetingProviderNotConfigured: "MEETING_PROVIDER_NOT_CONFIGURED",

	// Project mail (team mailboxes) — see components/projects/mail/* and
	// mail-api.ts. Four of these arrive with 409 and mean four different things to
	// the person looking at the settings block: re-enter the password
	// (AuthFailed), enter it again because the server's key changed
	// (EncryptionRequired), reconnect the mailbox (MailboxRevoked), or ask the
	// tenant's administrator to switch sending back on (SendRefused).
	MailboxNotFound: "MAIL_MAILBOX_NOT_FOUND",
	MailThreadNotFound: "MAIL_THREAD_NOT_FOUND",
	MailMessageNotFound: "MAIL_MESSAGE_NOT_FOUND",
	// A ledger row or an attachment part that is gone; the mail screens have no
	// cache to drop for it, so they show the sentence and let the next read settle.
	MailNotFound: "MAIL_NOT_FOUND",
	MailAddressTaken: "MAIL_ADDRESS_TAKEN",
	MailAuthFailed: "MAIL_AUTH_FAILED",
	// The mail server is not answering. Retry later — nothing here needs fixing.
	MailUnreachable: "MAIL_UNREACHABLE",
	MailSendRefused: "MAIL_SEND_REFUSED",
	MailSendFailed: "MAIL_SEND_FAILED",
	// The headers are stored and the request is intact; only this letter's text is
	// out of reach, which the letter pane answers with a "load it again" action.
	MailBodyUnavailable: "MAIL_BODY_UNAVAILABLE",
	// The row's state refuses the move: a status this build cannot hold, a send out
	// of a read-only or frozen mailbox, a triage arrow the machine does not have.
	MailStatusInvalid: "MAIL_STATUS_INVALID",
	MailEncryptionRequired: "MAIL_ENCRYPTION_REQUIRED",
	MailboxRevoked: "MAIL_MAILBOX_REVOKED",
	// No OAuth application registered for that provider on this installation, so the
	// connect dialog hides the consent button instead of offering a dead one.
	MailOAuthNotConfigured: "MAIL_OAUTH_NOT_CONFIGURED",
	MailOAuthStateInvalid: "MAIL_OAUTH_STATE_INVALID",
	MailMessageDuplicate: "MAIL_MESSAGE_DUPLICATE",
	// A task is already being made from this request. The screen waits and refetches the
	// thread instead of clicking again, because the board may already hold the task.
	MailTaskInProgress: "MAIL_TASK_IN_PROGRESS",
	MailInvalid: "MAIL_INVALID",

	// Image generation — see admin settings' image section and
	// image-provider-api.ts. NotConfigured means no administrator has set the
	// workspace provider up yet, so an agent asking for a picture must say so
	// instead of retrying.
	ImageGenNotConfigured: "IMAGE_PROVIDER_NOT_CONFIGURED",
	ImageGenInvalidSettings: "IMAGE_PROVIDER_INVALID_SETTINGS",
	ImageGenPromptInvalid: "IMAGE_GENERATION_PROMPT_INVALID",
	ImageGenFailed: "IMAGE_GENERATION_FAILED",

	// Agents' web tools (web_search / web_fetch / save_page_to_knowledge) and the
	// admin settings row that configures them. NotConfigured means an
	// administrator has to choose a provider or type a key; Disabled means the
	// deployment or this agent is switched off; Blocked means the engine refused
	// us, so retrying now will not help. A search that found nothing is NOT an
	// error — it answers 200 with `status: "empty"` (see web-search-api.ts).
	WebSearchNotConfigured: "WEB_SEARCH_NOT_CONFIGURED",
	WebSearchDisabled: "WEB_SEARCH_DISABLED",
	WebSearchBlocked: "WEB_SEARCH_BLOCKED",
	WebSearchInvalidSettings: "WEB_SEARCH_INVALID_SETTINGS",
	WebSearchRateLimited: "WEB_SEARCH_RATE_LIMITED",
	WebSearchFailed: "WEB_SEARCH_FAILED",

	// Generic / request errors.
	BadRequest: "BAD_REQUEST",
	InternalError: "INTERNAL_ERROR",
} as const;

export type ApiErrorCode = (typeof ApiErrorCode)[keyof typeof ApiErrorCode];

/** Returns true when an Axios error is a 403 AUTH_PASSWORD_CHANGE_REQUIRED. */
export function isPasswordChangeRequired(err: unknown): boolean {
	const e = err as {
		response?: { status?: number; data?: { error_code?: string } };
	};
	return (
		e?.response?.status === 403 &&
		e?.response?.data?.error_code === ApiErrorCode.PasswordChangeRequired
	);
}

/** The HTTP status code of an Axios error's response, or undefined for a
 *  non-HTTP failure (network error, timeout) or a non-Axios error. */
export function getHttpStatus(error: unknown): number | undefined {
	return (error as { response?: { status?: number } } | undefined)?.response
		?.status;
}

/**
 * True for a plain "you don't have permission" 403 — every 403 except the
 * one that means something more specific and is already handled elsewhere
 * (AUTH_PASSWORD_CHANGE_REQUIRED triggers its own redirect to
 * /change-password in api-client.ts's response interceptor, so a component
 * reacting to it as a normal permission error would show a confusing
 * message for the instant before that redirect lands). Use this to decide
 * whether to render a NoPermissionState instead of a generic error state —
 * see that component's doc comment.
 */
export function isForbiddenError(error: unknown): boolean {
	return getHttpStatus(error) === 403 && !isPasswordChangeRequired(error);
}

/**
 * Returns true when an Axios error is a 404 TASK_NOT_FOUND — i.e. the API has
 * authoritatively confirmed the task doesn't exist, as opposed to a network
 * failure, timeout, or 5xx that says nothing about whether the task exists.
 */
export function isTaskNotFoundError(err: unknown): boolean {
	return getApiErrorCode(err) === ApiErrorCode.TaskNotFound;
}

/** Shape of the success envelope returned by the API on success. */
export interface SuccessEnvelope<T> {
	success: true;
	data: T;
	request_id?: string;
}

/** Shape of the error envelope returned by the API on failure. */
export interface ApiErrorEnvelope {
	success: false;
	error_code: ApiErrorCode;
	error: string;
	/**
	 * Structured, non-localized values for the handful of error codes that
	 * need them (e.g. `PLUGIN_INCOMPATIBLE_HOST_VERSION` carries
	 * `required_version`/`host_version`) — see `getApiErrorDetails`.
	 */
	error_details?: Record<string, string>;
	request_id?: string;
}

/** Discriminated union of all possible API response envelopes. */
export type ApiEnvelope<T> = SuccessEnvelope<T> | ApiErrorEnvelope;

/**
 * Extracts the `error_code` from an Axios error response.
 * Returns `null` when the error is not an API error envelope.
 */
export function getApiErrorCode(error: unknown): ApiErrorCode | null {
	const err = error as {
		response?: { data?: { error_code?: string } };
	};
	const code = err?.response?.data?.error_code;
	if (!code) return null;
	const known = Object.values(ApiErrorCode) as string[];
	return known.includes(code) ? (code as ApiErrorCode) : null;
}

/**
 * Extracts the human-readable `error` message from an API error envelope.
 * This is free-text set by the server and is never localized — prefer
 * `getApiErrorDetails` plus a translated string with interpolation when the
 * code supports it, and fall back to this only for unrecognized codes.
 * Returns `null` when the error is not an API error envelope.
 */
export function getApiErrorMessage(error: unknown): string | null {
	const err = error as {
		response?: { data?: { error?: string } };
	};
	return err?.response?.data?.error ?? null;
}

/**
 * Extracts the structured `error_details` map from an API error envelope
 * (see `ApiErrorEnvelope.error_details`) — values here are plain data (IDs,
 * version numbers), never translated text, so they're safe to interpolate
 * into a locally translated string. Returns `null` when absent.
 */
export function getApiErrorDetails(
	error: unknown,
): Record<string, string> | null {
	const err = error as {
		response?: { data?: { error_details?: Record<string, string> } };
	};
	return err?.response?.data?.error_details ?? null;
}

/**
 * Seconds a rate-limited or locked-out caller should wait, from the
 * `retry_after_seconds` error detail or the `Retry-After` header. Returns
 * `null` when the server gave none.
 */
export function getRetryAfterSeconds(error: unknown): number | null {
	const fromDetails = Number(getApiErrorDetails(error)?.retry_after_seconds);
	if (Number.isFinite(fromDetails) && fromDetails > 0) return fromDetails;
	const header = (error as { response?: { headers?: Record<string, unknown> } })
		?.response?.headers?.["retry-after"];
	const fromHeader = Number(header);
	return Number.isFinite(fromHeader) && fromHeader > 0 ? fromHeader : null;
}

/**
 * Formats a wait as a localized duration ("15 minutes", "40 seconds"),
 * rounding up so the user is never told to retry too early.
 */
export function formatWait(seconds: number, locale: string): string {
	const minutes = seconds >= 60;
	return new Intl.NumberFormat(locale, {
		style: "unit",
		unit: minutes ? "minute" : "second",
		unitDisplay: "long",
	}).format(minutes ? Math.ceil(seconds / 60) : Math.ceil(seconds));
}

/**
 * The "too many attempts" sign-in message, naming the wait when the server
 * said how long it is. `t` and `locale` come from the `auth` namespace hook.
 */
export function tooManyAttemptsMessage(
	error: unknown,
	t: TFunction<"auth">,
	locale: string,
): string {
	const wait = getRetryAfterSeconds(error);
	return wait === null
		? t("login.errors.tooManyAttempts")
		: t("login.errors.tooManyAttemptsWait", {
				time: formatWait(wait, locale),
			});
}
