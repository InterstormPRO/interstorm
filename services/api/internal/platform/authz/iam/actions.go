package iam

// Action is an IAM action name of the form "domain:verb". Statements may also
// use the wildcards "*" and "domain:*", which are not Actions themselves.
type Action string

// Built-in actions. Route gates, services and the plugin runtime refer to
// these; role policies name them as strings.
const (
	ActionUsersRead   Action = "users:read"
	ActionUsersWrite  Action = "users:write"
	ActionUsersDelete Action = "users:delete"

	// Service accounts: workspace-level non-human accounts with their own API
	// keys and roles. Managing a service account includes minting its keys, so
	// service_accounts:write is root-equivalent over what the account may do.
	ActionServiceAccountsRead  Action = "service_accounts:read"
	ActionServiceAccountsWrite Action = "service_accounts:write"

	// Roles: defining, reading and attaching roles (platform-wide and
	// project roles alike).
	ActionRolesRead   Action = "roles:read"
	ActionRolesWrite  Action = "roles:write"
	ActionRolesAssign Action = "roles:assign"

	ActionProjectsRead   Action = "projects:read"
	ActionProjectsWrite  Action = "projects:write"
	ActionProjectsCreate Action = "projects:create"
	ActionProjectsDelete Action = "projects:delete"

	// ActionProjectsAccessWrite is the super admin's gate over what a project
	// is and how far it reaches: its kind (standard/site), the sites module
	// flag and the cross-project allow-list (migration 000155). It deliberately
	// has no platform root, so iam.PlatformResource answers "*" and only a "*"
	// holder passes — assigning a kind or opening a route into another
	// project's tasks must never come from a workspace role's "projects:*".
	ActionProjectsAccessWrite Action = "projects.access:write"

	ActionProjectMembersRead  Action = "project.members:read"
	ActionProjectMembersWrite Action = "project.members:write"

	// ActionProjectActivitiesRead gates the project-wide activity log.
	ActionProjectActivitiesRead Action = "project.activities:read"
	// ActionProjectExport gates exporting a project's data.
	ActionProjectExport Action = "project:export"

	ActionTasksRead  Action = "tasks:read"
	ActionTasksWrite Action = "tasks:write"

	ActionMeetingsWrite Action = "meetings:write"

	// Project task schema: redefining task types, statuses and custom fields
	// (distinct from editing task content, which is tasks:write).
	ActionProjectSettingsTaskTypesWrite    Action = "project.settings.task_types:write"
	ActionProjectSettingsTaskStatusesWrite Action = "project.settings.task_statuses:write"
	ActionProjectSettingsCustomFieldsWrite Action = "project.settings.custom_fields:write"

	ActionSprintsRead  Action = "sprints:read"
	ActionSprintsWrite Action = "sprints:write"
	ActionViewsRead    Action = "views:read"
	ActionViewsWrite   Action = "views:write"
	ActionDocsRead     Action = "docs:read"
	ActionDocsWrite    Action = "docs:write"

	ActionAgentsRead         Action = "agents:read"
	ActionAgentsWrite        Action = "agents:write"
	ActionConversationsRead  Action = "conversations:read"
	ActionConversationsWrite Action = "conversations:write"

	// Data connectors a project owns: its knowledge bases, SQL connections and
	// 1C publications. Workspace-wide connectors stay under "settings" (see
	// ActionSettingsWrite); these two govern the rows a project created, so a
	// project administrator can connect its own systems without the
	// workspace-wide settings tier.
	ActionConnectionsRead  Action = "connections:read"
	ActionConnectionsWrite Action = "connections:write"

	// Mail: the team mailboxes a project reads and answers. Three actions because the
	// three things a mailbox lets you do are separate risks. Read opens the letters,
	// which are other people's correspondence arriving at an address the project does
	// not own; write answers from it, which sends a sentence to a client under the
	// company's name; connect hands the installation someone's credential and points it
	// at a server, which is why it is not part of write.
	//
	// Nothing here reaches a provider's OAuth application: that registration is a row
	// in mail_oauth_applications, edited on the settings screen under settings:write,
	// and never an environment variable. A project administrator who can connect a
	// mailbox therefore uses the application their instance configured, and cannot
	// redirect its consent flow anywhere.
	//
	// None of the three has a platform root: mail is project-scoped like connections and
	// environments, so a workspace role's named permissions never reach a project's
	// mailbox, and iam.PlatformRootFor answers "" for them on purpose.
	ActionMailRead    Action = "mail:read"
	ActionMailWrite   Action = "mail:write"
	ActionMailConnect Action = "mail:connect"

	// Environments: Connect (an interactive shell / SSH key) is a separate
	// capability from configuring the environment (Write).
	ActionEnvironmentsRead    Action = "environments:read"
	ActionEnvironmentsWrite   Action = "environments:write"
	ActionEnvironmentsConnect Action = "environments:connect"

	// Sites: the Astro sites a project owns. Like mail, connections and
	// environments these are project-scoped and have no platform root, so
	// iam.PlatformRootFor answers "" for them on purpose. Write covers
	// creating, editing and deleting a site and saving its content; the
	// publish targets a site deploys to reuse connections:read/write.
	ActionSitesRead  Action = "sites:read"
	ActionSitesWrite Action = "sites:write"

	ActionWorkflowsRead  Action = "workflows:read"
	ActionWorkflowsWrite Action = "workflows:write"

	ActionAnnotationsRead    Action = "annotations:read"
	ActionAnnotationsWrite   Action = "annotations:write"
	ActionAnnotationsResolve Action = "annotations:resolve"

	ActionSettingsWrite Action = "settings:write"
	// ActionSettingsSSOWrite is root-equivalent: a provider that links
	// accounts by email signs in as any account with a matching email.
	ActionSettingsSSOWrite Action = "settings.sso:write"
	// ActionSettingsLLMWrite controls which providers and models users may
	// select for new agents. Only SUPER_ADMIN receives it by default.
	ActionSettingsLLMWrite Action = "settings.llm:write"
	// ActionSettingsSecurityWrite is root-equivalent too: it sets the login
	// policy (MFA requirement, IP allow-lists) and can reset another
	// account's MFA or allow-list, which removes the protection on it. It
	// shares the "sso" platform root so no wildcard grant over "settings"
	// carries it.
	ActionSettingsSecurityWrite Action = "settings.security:write"
	// ActionSettingsBlocksWrite controls the automation block registry: which
	// blocks the automation builder offers instance-wide. Not root-equivalent
	// — it changes what can be built, never who may sign in or where data
	// goes — so it stays under the plain "settings" platform root and only
	// SUPER_ADMIN holds it by default.
	ActionSettingsBlocksWrite Action = "settings.blocks:write"
	// ActionSettingsCostWrite decides what every member sees as their spend:
	// the display currency and the two modifiers (dollar markup, ruble purchase
	// rate). Like the block registry it is not root-equivalent — it reveals and
	// reshapes a number, it never opens a door — so it stays under the plain
	// "settings" platform root and only SUPER_ADMIN holds it by default. It also
	// gates reading the raw cost_usd back out of the conversation payloads.
	ActionSettingsCostWrite Action = "settings.cost:write"
	// ActionSettingsFeedbackWrite controls the error-report module's SMTP
	// server and recipient list — the one place a report leaves the
	// installation. Not root-equivalent (it opens no account), so it stays
	// under the plain "settings" platform root and only SUPER_ADMIN holds it
	// by default, like the cost display.
	ActionSettingsFeedbackWrite Action = "settings.feedback:write"

	ActionPluginsRead  Action = "plugins:read"
	ActionPluginsWrite Action = "plugins:write"

	// Git: the repositories a project linked through a Git provider plugin.
	// Write covers linking and unlinking and minting a credential that can
	// push; Read covers listing and minting a read-only credential.
	ActionGitRead  Action = "git:read"
	ActionGitWrite Action = "git:write"
	// ActionGitApprove gates approving a change request. It is separate from
	// write so a role can comment and request changes without being able to
	// satisfy a required review.
	ActionGitApprove Action = "git:approve"
	// ActionGitMerge gates merging a change request; off in every default role.
	ActionGitMerge Action = "git:merge"

	// ActionGitConnectionsManage gates creating and deleting the connections
	// (GitHub Apps, access tokens) that belong to one project. Workspace
	// connections are governed by ActionGitIdentitiesManage instead.
	ActionGitConnectionsManage Action = "git.connections:manage"

	// ActionGitIdentitiesManage gates the instance's bot identities on Git
	// platforms: creating them (which creates an app/bot on the platform),
	// listing and deleting them. It is a workspace-level privilege: an
	// identity can act on every repository it is installed on.
	ActionGitIdentitiesManage Action = "git.identities:manage"
)

// BuiltinActions returns every built-in action, in declaration order.
func BuiltinActions() []Action {
	return []Action{
		ActionUsersRead, ActionUsersWrite, ActionUsersDelete,
		ActionServiceAccountsRead, ActionServiceAccountsWrite,
		ActionRolesRead, ActionRolesWrite, ActionRolesAssign,
		ActionProjectsRead, ActionProjectsWrite, ActionProjectsCreate, ActionProjectsDelete, ActionProjectsAccessWrite,
		ActionProjectMembersRead, ActionProjectMembersWrite,
		ActionProjectActivitiesRead, ActionProjectExport,
		ActionTasksRead, ActionTasksWrite, ActionMeetingsWrite,
		ActionProjectSettingsTaskTypesWrite, ActionProjectSettingsTaskStatusesWrite, ActionProjectSettingsCustomFieldsWrite,
		ActionSprintsRead, ActionSprintsWrite, ActionViewsRead, ActionViewsWrite, ActionDocsRead, ActionDocsWrite,
		ActionAgentsRead, ActionAgentsWrite, ActionConversationsRead, ActionConversationsWrite,
		ActionConnectionsRead, ActionConnectionsWrite,
		ActionMailRead, ActionMailWrite, ActionMailConnect,
		ActionEnvironmentsRead, ActionEnvironmentsWrite, ActionEnvironmentsConnect,
		ActionSitesRead, ActionSitesWrite,
		ActionWorkflowsRead, ActionWorkflowsWrite,
		ActionAnnotationsRead, ActionAnnotationsWrite, ActionAnnotationsResolve,
		ActionSettingsWrite, ActionSettingsSSOWrite, ActionSettingsLLMWrite, ActionSettingsSecurityWrite, ActionSettingsBlocksWrite, ActionSettingsCostWrite, ActionSettingsFeedbackWrite, ActionPluginsRead, ActionPluginsWrite,
		ActionGitRead, ActionGitWrite, ActionGitApprove, ActionGitMerge, ActionGitConnectionsManage, ActionGitIdentitiesManage,
	}
}

var builtinSet = func() map[string]struct{} {
	m := map[string]struct{}{}
	for _, a := range BuiltinActions() {
		m[string(a)] = struct{}{}
	}
	return m
}()

// IsBuiltinAction reports whether action is one of the host's own actions. Any
// other action belongs to a plugin (it declares it in its manifest).
func IsBuiltinAction(action string) bool {
	_, ok := builtinSet[action]
	return ok
}

// PluginProjectResource names a plugin inside a project:
// "project/<projectID>/plugin/<pluginID>". A plugin's own actions are checked
// on it, so a role can grant a plugin's permissions in one project only.
func PluginProjectResource(projectID, pluginID string) string {
	return "project/" + projectID + "/plugin/" + pluginID
}
