// Package router wires global middleware and all route groups onto a chi.Router.
package router

import (
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"time"

	"github.com/go-chi/chi/v5"
	chimw "github.com/go-chi/chi/v5/middleware"
	"github.com/google/uuid"

	"github.com/InterstormPRO/interstorm/services/api/internal/platform/authz/iam"
	jwttoken "github.com/InterstormPRO/interstorm/services/api/internal/platform/token"
	"github.com/InterstormPRO/interstorm/services/api/internal/transport/http/handler"
	"github.com/InterstormPRO/interstorm/services/api/internal/transport/http/httpx"
	httpmw "github.com/InterstormPRO/interstorm/services/api/internal/transport/http/middleware"
)

// Deps holds all handler and middleware dependencies.
type Deps struct {
	TokenManager *jwttoken.Manager
	APIKeyAuth   httpmw.APIKeyAuthenticator
	// IAM decides every route gate (see guards).
	IAM     *iam.Authorizer
	Health  *handler.HealthHandler
	Version *handler.VersionHandler
	Auth    *handler.AuthHandler
	User    *handler.UserHandler
	// Role serves the IAM roles and attachments API; RoleAttachments backs the
	// assignment gates (which roles a request adds and removes). Both are
	// optional: without Role the API is not mounted.
	Role            *handler.RoleHandler
	RoleAttachments httpmw.RoleAttachmentLookup
	Project         *handler.ProjectHandler
	Task            *handler.TaskHandler
	Meeting         *handler.MeetingHandler
	// MeetingProviders serves the admin STT/LLM provider settings of the
	// meetings module; optional, present only while meetings are enabled.
	MeetingProviders *handler.MeetingProviderHandler
	// ImageProviders serves the admin image generation provider settings and
	// its probe; optional.
	ImageProviders *handler.ImageProviderHandler
	// DocautoProviders serves the admin tab that chooses where the document
	// blocks' extraction model comes from, plus the recognition diagnostics;
	// optional.
	DocautoProviders *handler.DocautoProviderHandler
	Sprint           *handler.SprintHandler
	View             *handler.ViewHandler
	Attachment       *handler.AttachmentHandler
	Document         *handler.DocumentHandler
	DocFile          *handler.DocFileHandler
	Notification     *handler.NotificationHandler
	APIKey           *handler.APIKeyHandler
	Plugin           *handler.PluginHandler
	Skills           *handler.SkillsHandler
	// SkillPackages serves the workspace catalog of multi-file skills; optional.
	SkillPackages *handler.SkillPackageHandler
	// PluginAssets streams plugin bundle files out of the plugin store; optional.
	PluginAssets *handler.PluginAssetsHandler
	Agent        *handler.AgentHandler
	// ServiceAccount serves /admin/service-accounts; optional.
	ServiceAccount *handler.ServiceAccountHandler
	// AgentEnvironments / SessionEnvironments back the chat environment
	// gates (guards.ChatEnvironment / SessionEnvironment).
	AgentEnvironments httpmw.AgentEnvironmentLookup
	// AgentScopes tells whether a project agent is global, so the project
	// agent write routes can require workspace-level agents:write for it.
	AgentScopes httpmw.AgentScopeLookup
	// MemberPrincipals resolves the assignees of a task request to principals.
	TaskNumbers httpmw.TaskNumberLookup
	// Conversations resolves a conversation addressed by id alone (the agent
	// API) to its project, for the conversations:read gate.
	Conversations    httpmw.ConversationLookup
	MemberPrincipals httpmw.MemberPrincipalLookup
	// ChangeHeads stamps project reads with the change-log head (X-Change-Seq),
	// so a realtime client can start its feed where its data was read. Optional.
	ChangeHeads         httpmw.ChangeHeadReader
	SessionEnvironments httpmw.SessionEnvironmentLookup
	Environment         *handler.EnvironmentHandler
	// Site serves the project's Astro sites (the Sites section); optional,
	// the routes only exist once migration 000132 is applied.
	Site *handler.SiteHandler
	// SiteModules tells whether a project has its sites module switched on
	// (projects.sites_enabled, migration 000155), which the gates of every
	// /sites route require after their IAM check. Required together with Site:
	// without it those routes answer 500 rather than losing their gate.
	SiteModules httpmw.SiteModuleLookup
	// CrossAccess answers whether the project an agent conversation lives in may
	// write tasks in the project a route addresses (project_cross_access,
	// migration 000155). It guards every task-write route; only requests bound to
	// a project conversation consult it, and only projects of the site kind are
	// bound by the list. Optional: without it those routes answer 500 for a
	// cross-project write instead of losing the barrier.
	CrossAccess httpmw.CrossProjectGate
	// Git serves the linked-repository, credential and webhook endpoints; optional.
	Git          *handler.GitHandler
	Annotation   *handler.AnnotationHandler
	Conversation *handler.ConversationHandler
	Automation   *handler.AutomationHandler
	// AutomationBlocks serves the superadmin registry of built-in automation
	// blocks; optional.
	AutomationBlocks *handler.AutomationBlockHandler
	// Docauto serves the document-automation forms and parsed documents the
	// two docauto blocks work with; optional.
	Docauto  *handler.DocautoHandler
	Settings *handler.SettingsHandler
	// Feedback serves the in-app error-report intake and the superadmin
	// SMTP/recipient settings tab; optional.
	Feedback *handler.FeedbackHandler
	// LLMCatalog serves the superadmin provider/model overrides and the
	// effective catalog used by agent forms; optional.
	LLMCatalog *handler.LLMCatalogHandler
	// Embedding serves the admin embedding-provider settings of the RAG
	// knowledge base; optional.
	Embedding *handler.EmbeddingHandler
	// Rag serves the knowledge-base tools an agent calls with its own key
	// (rag_search / rag_list_documents); optional, absent without kb-db.
	Rag *handler.RAGHandler
	// WebSearch serves the agents' web tools (web_search / web_fetch /
	// save_page_to_knowledge) on the same agent-key contract as Rag above;
	// optional, absent when no search client could be built.
	WebSearch *handler.WebSearchHandler
	// WebSearchSettings serves the admin row that chooses which search provider
	// the agents ask, and the live probe of it; optional for the same reason.
	WebSearchSettings *handler.WebSearchSettingsHandler
	// Knowledge serves the workspace knowledge-base management API and the
	// per-agent bindings of the agent settings' "Знания и данные" section;
	// optional, absent without kb-db.
	Knowledge *handler.KnowledgeHandler
	// SQLConn serves the workspace's SQL data connectors (phase 5, task 5.1)
	// and the per-agent bindings of the same "Знания и данные" section;
	// optional.
	SQLConn *handler.SQLConnectionHandler
	// Onec serves the workspace's 1C data connectors (phase 5, task 5.4) and
	// the per-agent bindings of the same "Знания и данные" section; optional.
	Onec *handler.OnecConnectionHandler
	// Drive serves the cloud-drive connector: workspace and project
	// connectors, a member's own accounts, the OAuth consent round trip and
	// the folder browser of the automation node panel; optional.
	Drive *handler.DriveHandler
	// Mail serves the mail service desk: a project's team mailboxes, the requests
	// their letters form, replies and new letters, and — under settings:write — the
	// administrator's OAuth applications. Optional: the routes only exist once
	// migrations 000128 to 000130 are applied.
	Mail *handler.MailHandler
	// HTTPSecret serves the named secret values an outbound automation block
	// references instead of embedding into its config; optional, because the
	// routes only exist once migration 000121 is applied.
	HTTPSecret *handler.HttpSecretHandler
	// APICalls serves the journal of the two outbound blocks: the repeat guard's
	// record of what a workflow actually sent; optional.
	APICalls *handler.APICallHandler
	SSO      *handler.SSOHandler
	// MFA serves TOTP enrollment and the admin login-security endpoints; optional.
	MFA             *handler.MFAHandler
	ProjectActivity *handler.ProjectActivityHandler
	ProjectExport   *handler.ProjectExportHandler
	Log             *slog.Logger
	// CORSAllowedOrigins is the CORS allow-list — see corsMiddleware. A nil
	// or empty slice (the zero value, so every existing caller of this
	// struct literal keeps working unchanged) is treated the same as ["*"]:
	// reflect Access-Control-Allow-Origin: * for every request.
	CORSAllowedOrigins []string
	// AuthRateLimit caps requests per minute per client IP on each public
	// credential endpoint under /auth; refresh gets 3x. 0 (the zero value)
	// disables the limits.
	AuthRateLimit int
}

// New builds and returns a configured http.Handler.
func New(deps Deps) http.Handler {
	r := chi.NewRouter()

	// require builds the permission gate each route declares — see guards.
	require := newGuards(deps)

	// Global middleware
	r.Use(requestIDMiddleware())
	r.Use(loggerMiddleware(deps.Log))
	r.Use(chimw.Recoverer)
	r.Use(corsMiddleware(deps.CORSAllowedOrigins))

	r.Route("/api", func(r chi.Router) {
		// Public routes
		r.Get("/healthz", deps.Health.Check)

		r.Route("/v1", func(r chi.Router) {
			// Version / update check — public, no auth required.
			if deps.Version != nil {
				r.Get("/version", deps.Version.Check)
				r.Get("/releases", deps.Version.ListReleases)
			}

			// Workspace branding — public, no auth required. Read pre-login
			// (login page) and on every page load, so it can't sit behind
			// the Authn middleware the way /admin/settings' writes do below.
			if deps.Settings != nil {
				r.Get("/branding", deps.Settings.GetBranding)
			}

			// Environment deployment config (subdomain base / SSH bastion
			// host) — public, no auth required, same "read on every
			// relevant page load" shape as /branding above. Not
			// project-scoped (unlike every other /environments route
			// below): both values are a single deployment-wide setting,
			// not something that varies per project.
			if deps.Environment != nil {
				r.Get("/environments/config", deps.Environment.GetConfig)
			}

			// Auth. Every public endpoint here is rate-limited per client IP
			// (password guessing, token-set brute force, and SSO login
			// filling Redis with sign-in attempts). Each endpoint has its own
			// budget so refreshes can't starve logins.
			authLimitWith := func(perMinute int, onLimited http.Handler) func(http.Handler) http.Handler {
				if perMinute <= 0 {
					return func(next http.Handler) http.Handler { return next }
				}
				return httpmw.RateLimit(perMinute, time.Minute, onLimited)
			}
			authLimit := func(perMinute int) func(http.Handler) http.Handler {
				return authLimitWith(perMinute, nil)
			}
			r.Route("/auth", func(r chi.Router) {
				r.With(authLimit(deps.AuthRateLimit)).Post("/login", deps.Auth.Login)
				r.With(authLimit(deps.AuthRateLimit)).Post("/mfa/verify", deps.Auth.VerifyMFA)
				r.With(authLimit(3*deps.AuthRateLimit)).Post("/refresh", deps.Auth.Refresh)
				r.With(authLimit(3*deps.AuthRateLimit)).Post("/annotation-refresh", deps.Auth.AnnotationRefresh)
				r.With(httpmw.Authn(deps.TokenManager)).Post("/logout", deps.Auth.Logout)
				if deps.MFA != nil {
					// Public — the login page asks whether to offer the
					// password form (off in SSO-only mode) before sign-in.
					r.Get("/login-options", deps.MFA.LoginOptions)
					// Enrollment for an account that policy requires to use MFA
					// but that cannot sign in until it has; password-authenticated.
					r.With(authLimit(deps.AuthRateLimit)).Post("/mfa/passkey/options", deps.Auth.PasskeyOptions)
					r.With(authLimit(deps.AuthRateLimit)).Post("/mfa/passkey/verify", deps.Auth.PasskeyVerify)
					r.With(authLimit(deps.AuthRateLimit)).Post("/mfa/setup", deps.MFA.SetupBegin)
					r.With(authLimit(deps.AuthRateLimit)).Post("/mfa/setup/confirm", deps.MFA.SetupConfirm)
					r.With(authLimit(deps.AuthRateLimit)).Post("/mfa/setup/passkey/options", deps.MFA.SetupPasskeyBegin)
					r.With(authLimit(deps.AuthRateLimit)).Post("/mfa/setup/passkey/finish", deps.MFA.SetupPasskeyFinish)
				}
				// Public — the link a password-set-token email points to;
				// the token itself (not a session) proves the caller's right
				// to act on the account.
				r.With(authLimit(deps.AuthRateLimit)).Post("/password/set", deps.User.SetPassword)

				// SSO / OIDC sign-in — public: the login page lists the
				// enabled providers, and login/callback are top-level
				// browser navigations to and back from the provider.
				if deps.SSO != nil {
					r.Get("/sso/providers", deps.SSO.ListPublicProviders)
					// Browser navigations: over the limit, back to the login
					// page with an error rather than a bare JSON 429.
					ssoLimited := http.HandlerFunc(deps.SSO.RateLimited)
					r.With(authLimitWith(deps.AuthRateLimit, ssoLimited)).Get("/sso/{slug}/login", deps.SSO.Login)
					r.With(authLimitWith(deps.AuthRateLimit, ssoLimited)).Get("/sso/{slug}/callback", deps.SSO.Callback)
				}
			})

			// Guest links and LiveKit callbacks prove authorization with a
			// per-invite token or provider signature, not a project session.
			if deps.Meeting != nil {
				r.With(httpmw.RateLimit(60, time.Minute, nil)).Get("/meeting-invites/{token}", deps.Meeting.GetGuestInvite)
				r.With(httpmw.RateLimit(30, time.Minute, nil)).Post("/meeting-invites/{token}/join", deps.Meeting.JoinGuest)
				r.With(httpmw.RateLimit(120, time.Minute, nil)).Post("/webhooks/livekit", deps.Meeting.LiveKitWebhook)
			}

			// Users
			r.Route("/users", func(r chi.Router) {
				r.Use(httpmw.Authn(deps.TokenManager, deps.APIKeyAuth))
				// Password change allowed even with MustChangePassword=true.
				r.With(httpmw.RequireJWTAuth()).Patch("/me/password", deps.User.ChangeMyPassword)

				// All other self-service routes require a fresh password.
				r.Group(func(r chi.Router) {
					r.Use(httpmw.RequireFreshPassword())
					r.Get("/me", deps.User.GetMe)
					r.Patch("/me", deps.User.UpdateMe)
					r.Get("/me/global-permissions", deps.User.GetMyGlobalPermissions)
					if deps.MFA != nil {
						r.Group(func(r chi.Router) {
							r.Use(httpmw.RequireJWTAuth())
							r.Get("/me/mfa", deps.MFA.Status)
							r.Post("/me/mfa/enroll", deps.MFA.Begin)
							r.Post("/me/mfa/confirm", deps.MFA.Confirm)
							r.Post("/me/mfa/disable", deps.MFA.Disable)
							r.Post("/me/mfa/recovery-codes", deps.MFA.RegenerateRecoveryCodes)
							r.Get("/me/passkeys", deps.MFA.ListPasskeys)
							r.Post("/me/passkeys/register/options", deps.MFA.BeginPasskeyRegistration)
							r.Post("/me/passkeys/register/finish", deps.MFA.FinishPasskeyRegistration)
							r.Post("/me/passkeys/verify/options", deps.MFA.BeginPasskeyVerification)
							r.Delete("/me/passkeys/{passkeyId}", deps.MFA.DeletePasskey)
						})
					}
					r.Post("/me/avatar/initiate-upload", deps.User.InitiateAvatarUpload)
					r.Post("/me/avatar/complete-upload", deps.User.CompleteAvatarUpload)
					r.Delete("/me/avatar", deps.User.DeleteAvatar)

					// Cross-project "assigned to me" tasks — home page widget.
					if deps.Task != nil {
						r.Get("/me/tasks", deps.Task.ListAssignedToMe)
					}

					// Cross-project meetings — home page calendar widget. The
					// caller's own account is the whole scope, so no IAM action
					// guards it; the repository predicate does the filtering.
					if deps.Meeting != nil {
						r.Get("/me/meetings", deps.Meeting.ListForAccount)
					}

					// API key management — JWT/cookie auth only.
					if deps.APIKey != nil {
						r.Group(func(r chi.Router) {
							r.Use(httpmw.RequireJWTAuth())
							r.Get("/me/api-keys", deps.APIKey.List)
							r.Post("/me/api-keys", deps.APIKey.Create)
							r.Delete("/me/api-keys/{keyId}", deps.APIKey.Revoke)
						})
					}

					// Notification routes
					if deps.Notification != nil {
						r.Get("/me/notifications", deps.Notification.List)
						r.Patch("/me/notifications/{notificationId}/read", deps.Notification.MarkAsRead)
						r.Post("/me/notifications/read-all", deps.Notification.MarkAllAsRead)
					}
				})
			})

			// In-app error reports. Any signed-in member may send one — the
			// report is about their own session — and the service scopes it
			// to the caller and rate-limits it per account. Delivery happens
			// asynchronously in the feedback worker.
			if deps.Feedback != nil {
				r.Group(func(r chi.Router) {
					r.Use(httpmw.Authn(deps.TokenManager, deps.APIKeyAuth))
					r.Use(httpmw.RequireFreshPassword())
					r.Post("/feedback/reports", deps.Feedback.CreateReport)
				})
			}

			// Admin
			r.Route("/admin", func(r chi.Router) {
				r.Use(httpmw.Authn(deps.TokenManager, deps.APIKeyAuth))
				r.Use(httpmw.RequireFreshPassword())

				// User management. Create/update edit the profile only: a user's
				// roles are a privilege of their own (roles:assign) and are
				// changed solely by PUT /users/{userId}/roles below.
				r.With(require.Global(iam.ActionUsersRead)).Get("/users", deps.User.ListUsers)
				r.With(require.Global(iam.ActionUsersRead)).Get("/users/cursor", deps.User.ListUsersByCursor)
				r.With(require.Global(iam.ActionUsersWrite)).Post("/users", deps.User.CreateUser)
				r.With(require.Global(iam.ActionUsersRead)).Get("/users/{userId}", deps.User.GetUserByID)
				r.With(require.Global(iam.ActionUsersWrite)).Patch("/users/{userId}", deps.User.AdminUpdateUser)
				r.With(require.Global(iam.ActionUsersWrite)).Patch("/users/{userId}/password", deps.User.ResetPassword)
				r.With(require.Global(iam.ActionUsersDelete)).Delete("/users/{userId}", deps.User.DeleteUser)

				// IAM roles and attachments (platform roles, project_id NULL).
				// Reads and writes are gated on the role named in the URL
				// ("role/{roleId}"; collection routes on "role/*"). Saving a
				// policy additionally passes the escalation guard, and so does
				// making a role the default: nobody may hand out more than
				// they hold. Attachments are replace-sets (a user's
				// platform-wide roles, and a global agent's) gated like
				// iam:PassRole: roles:assign on role/{roleId} of each role the
				// request adds or removes; what the assigner holds is not asked.
				if deps.Role != nil {
					r.With(require.Global(iam.ActionRolesRead)).Get("/roles", deps.Role.List)
					r.With(require.Global(iam.ActionRolesWrite)).Post("/roles", deps.Role.Create)
					r.With(require.PlatformEntity("role", "roleId", resRole, iam.ActionRolesRead)).Get("/roles/{roleId}", deps.Role.Get)
					r.With(require.PlatformEntity("role", "roleId", resRole, iam.ActionRolesWrite)).Put("/roles/{roleId}", deps.Role.Update)
					r.With(require.PlatformEntity("role", "roleId", resRole, iam.ActionRolesWrite)).Delete("/roles/{roleId}", deps.Role.Delete)
					r.With(require.PlatformEntity("role", "roleId", resRole, iam.ActionRolesWrite)).Put("/roles/{roleId}/default", deps.Role.SetDefault)

					r.With(require.PlatformEntity("user", "userId", resUser, iam.ActionRolesRead)).Get("/users/{userId}/roles", deps.Role.ListUserRoles)
					r.With(require.AssignUserRoles()).Put("/users/{userId}/roles", deps.Role.ReplaceUserRoles)

					r.With(require.ServiceAccount(iam.ActionRolesRead, iam.ActionServiceAccountsRead)).Get("/service-accounts/{serviceAccountId}/roles", deps.Role.ListServiceAccountRoles)
					r.With(require.ServiceAccount(iam.ActionServiceAccountsWrite), require.AssignServiceAccountRoles()).Put("/service-accounts/{serviceAccountId}/roles", deps.Role.ReplaceServiceAccountRoles)

					r.With(require.GlobalAgentRoles(iam.ActionRolesRead, iam.ActionAgentsRead)).Get("/agents/{agentId}/roles", deps.Role.ListAgentRoles)
					r.With(require.GlobalAgentRoles(iam.ActionAgentsWrite), require.AssignGlobalAgentRoles()).Put("/agents/{agentId}/roles", deps.Role.ReplaceAgentRoles)
				}

				// Service accounts: workspace-level non-human accounts with their own
				// API keys and roles (roles are served with the role routes above).
				// Minting or revoking a key needs a signed-in session, never another
				// API key, so a leaked key cannot create more credentials.
				if deps.ServiceAccount != nil {
					sa := deps.ServiceAccount
					r.With(require.Global(iam.ActionServiceAccountsRead)).Get("/service-accounts", sa.List)
					r.With(require.Global(iam.ActionServiceAccountsWrite)).Post("/service-accounts", sa.Create)
					r.With(require.ServiceAccount(iam.ActionServiceAccountsRead)).Get("/service-accounts/{serviceAccountId}", sa.Get)
					r.With(require.ServiceAccount(iam.ActionServiceAccountsWrite)).Patch("/service-accounts/{serviceAccountId}", sa.Update)
					r.With(require.ServiceAccount(iam.ActionServiceAccountsWrite)).Delete("/service-accounts/{serviceAccountId}", sa.Delete)

					r.With(require.ServiceAccount(iam.ActionServiceAccountsWrite)).Post("/service-accounts/{serviceAccountId}/avatar/initiate-upload", sa.InitiateAvatarUpload)
					r.With(require.ServiceAccount(iam.ActionServiceAccountsWrite)).Post("/service-accounts/{serviceAccountId}/avatar/complete-upload", sa.CompleteAvatarUpload)
					r.With(require.ServiceAccount(iam.ActionServiceAccountsWrite)).Delete("/service-accounts/{serviceAccountId}/avatar", sa.DeleteAvatar)

					r.With(httpmw.RequireJWTAuth(), require.ServiceAccount(iam.ActionServiceAccountsRead)).Get("/service-accounts/{serviceAccountId}/api-keys", sa.ListAPIKeys)
					r.With(httpmw.RequireJWTAuth(), require.ServiceAccount(iam.ActionServiceAccountsWrite), require.HoldServiceAccountRoles()).Post("/service-accounts/{serviceAccountId}/api-keys", sa.CreateAPIKey)
					r.With(httpmw.RequireJWTAuth(), require.ServiceAccount(iam.ActionServiceAccountsWrite)).Delete("/service-accounts/{serviceAccountId}/api-keys/{keyId}", sa.RevokeAPIKey)
				}

				// Global agent management — CRUD for AgentScopeGlobal agents,
				// mirroring the user/global-role shape above. Global agents are
				// not tied to any project; they're attached to one later via the
				// same "invite a member" flow used for humans (POST
				// /projects/{projectId}/members with agent_id set — see below).
				if deps.Agent != nil {
					r.With(require.Global(iam.ActionAgentsRead)).Get("/agents", deps.Agent.ListGlobalAgents)
					r.With(require.Global(iam.ActionAgentsWrite)).Post("/agents", deps.Agent.CreateGlobalAgent)
					r.With(require.Global(iam.ActionAgentsRead)).Get("/agents/{agentId}", deps.Agent.GetGlobalAgent)
					r.With(require.Global(iam.ActionAgentsWrite)).Patch("/agents/{agentId}", deps.Agent.UpdateGlobalAgent)
					r.With(require.Global(iam.ActionAgentsWrite)).Delete("/agents/{agentId}", deps.Agent.DeleteGlobalAgent)

					// An agent's roles are replaced through PUT /agents/{agentId}/roles
					// (roles:assign on top of agents:write), registered with the role routes.

					// ACP local bridge
					r.With(httpmw.RequireJWTAuth(), require.Global(iam.ActionAgentsWrite), require.HoldGlobalAgentRoles()).Post("/agents/{agentId}/acp-bridge-token", deps.Agent.GenerateGlobalACPBridgeToken)
					r.With(require.Global(iam.ActionAgentsRead)).Get("/agents/{agentId}/acp-bridge-status", deps.Agent.GetGlobalACPBridgeStatus)
					r.With(httpmw.RequireJWTAuth(), require.Global(iam.ActionAgentsWrite), require.HoldGlobalAgentRoles()).Post("/agents/{agentId}/mcp-agent-key", deps.Agent.GenerateGlobalAgentMCPKey)

					// Avatar
					r.With(require.Global(iam.ActionAgentsWrite)).Post("/agents/{agentId}/avatar/initiate-upload", deps.Agent.InitiateGlobalAvatarUpload)
					r.With(require.Global(iam.ActionAgentsWrite)).Post("/agents/{agentId}/avatar/complete-upload", deps.Agent.CompleteGlobalAvatarUpload)
					r.With(require.Global(iam.ActionAgentsWrite)).Delete("/agents/{agentId}/avatar", deps.Agent.DeleteGlobalAvatar)

					// MCP servers
					r.With(require.Global(iam.ActionAgentsRead)).Get("/agents/{agentId}/mcp-servers", deps.Agent.ListGlobalAgentMCPServers)
					r.With(require.Global(iam.ActionAgentsWrite)).Post("/agents/{agentId}/mcp-servers", deps.Agent.AddGlobalAgentMCPServer)
					r.With(require.Global(iam.ActionAgentsWrite)).Patch("/agents/{agentId}/mcp-servers/{serverId}", deps.Agent.UpdateGlobalAgentMCPServer)
					r.With(require.Global(iam.ActionAgentsWrite)).Delete("/agents/{agentId}/mcp-servers/{serverId}", deps.Agent.DeleteGlobalAgentMCPServer)

					// Skills
					r.With(require.Global(iam.ActionAgentsRead)).Get("/agents/{agentId}/skills", deps.Agent.ListGlobalAgentSkills)
					r.With(require.Global(iam.ActionAgentsWrite)).Post("/agents/{agentId}/skills", deps.Agent.AddGlobalAgentSkill)
					r.With(require.Global(iam.ActionAgentsWrite)).Patch("/agents/{agentId}/skills/{skillId}", deps.Agent.UpdateGlobalAgentSkill)
					r.With(require.Global(iam.ActionAgentsWrite)).Delete("/agents/{agentId}/skills/{skillId}", deps.Agent.DeleteGlobalAgentSkill)

					// Memories — what the agent remembers across conversations. A
					// global agent has no project, so these are its project-less
					// memories; project-scoped ones live under the project routes.
					r.With(require.Global(iam.ActionAgentsRead)).Get("/agents/{agentId}/memories", deps.Agent.ListGlobalAgentMemories)
					r.With(require.Global(iam.ActionAgentsWrite)).Post("/agents/{agentId}/memories", deps.Agent.AddGlobalAgentMemory)
					r.With(require.Global(iam.ActionAgentsWrite)).Delete("/agents/{agentId}/memories/{memoryId}", deps.Agent.DeleteGlobalAgentMemory)
					// Files a memory keeps next to its text: a separate route family from the
					// JSON POST above, because a request carrying files is multipart.
					r.With(require.Global(iam.ActionAgentsWrite)).Post("/agents/{agentId}/memories/files", deps.Agent.AddGlobalAgentMemoryWithFiles)
					r.With(require.Global(iam.ActionAgentsRead)).Get("/agents/{agentId}/memories/files/{fileId}/content", deps.Agent.GetGlobalAgentMemoryFileContent)
					r.With(require.Global(iam.ActionAgentsWrite)).Delete("/agents/{agentId}/memories/{memoryId}/files/{fileId}", deps.Agent.DeleteGlobalAgentMemory)

					// Knowledge bases — which of the workspace's bases this agent may
					// search. The binding is the whole authorization story (see
					// docs/architecture/knowledge-base.md), so editing it is agent
					// configuration: agents:write on this agent, nothing more.
					if deps.Knowledge != nil {
						r.With(require.Global(iam.ActionAgentsRead)).Get("/agents/{agentId}/kb-bindings", deps.Knowledge.ListBindings)
						r.With(require.Global(iam.ActionAgentsWrite)).Put("/agents/{agentId}/kb-bindings", deps.Knowledge.SetBindings)
					}

					// SQL connections — the same binding set the project agent's
					// settings edit; a connection belongs to the workspace, not to
					// the project the agent happens to live in.
					if deps.SQLConn != nil {
						r.With(require.Global(iam.ActionAgentsRead)).Get("/agents/{agentId}/sql-bindings", deps.SQLConn.ListBindings)
						r.With(require.Global(iam.ActionAgentsWrite)).Put("/agents/{agentId}/sql-bindings", deps.SQLConn.SetBindings)
					}

					// 1C publications — the same binding set again.
					if deps.Onec != nil {
						r.With(require.Global(iam.ActionAgentsRead)).Get("/agents/{agentId}/onec-bindings", deps.Onec.ListBindings)
						r.With(require.Global(iam.ActionAgentsWrite)).Put("/agents/{agentId}/onec-bindings", deps.Onec.SetBindings)
					}

					// Environment variables
					r.With(require.Global(iam.ActionAgentsRead)).Get("/agents/{agentId}/env-vars", deps.Agent.ListGlobalAgentEnvVars)
					r.With(require.Global(iam.ActionAgentsWrite)).Post("/agents/{agentId}/env-vars", deps.Agent.AddGlobalAgentEnvVar)
					r.With(require.Global(iam.ActionAgentsWrite)).Patch("/agents/{agentId}/env-vars/{envVarId}", deps.Agent.UpdateGlobalAgentEnvVar)
					r.With(require.Global(iam.ActionAgentsWrite)).Delete("/agents/{agentId}/env-vars/{envVarId}", deps.Agent.DeleteGlobalAgentEnvVar)
				}

				// Workspace branding (logo/favicon/primary color) — a
				// singleton, so no {id} in the path. Sub-routed under
				// "/settings/logo" and "/settings/favicon" with an "/avatar/…"
				// suffix so the frontend can drive both through the same
				// generic avatar-upload client/component used for
				// users/agents/projects (which always POSTs/DELETEs to
				// "{basePath}/avatar/…").
				if deps.Settings != nil {
					write := require.Global(iam.ActionSettingsWrite)
					r.With(write).Patch("/settings", deps.Settings.UpdateSettings)
					r.With(write).Post("/settings/logo/avatar/initiate-upload", deps.Settings.InitiateLogoUpload)
					r.With(write).Post("/settings/logo/avatar/complete-upload", deps.Settings.CompleteLogoUpload)
					r.With(write).Delete("/settings/logo/avatar", deps.Settings.DeleteLogo)
					r.With(write).Post("/settings/favicon/avatar/initiate-upload", deps.Settings.InitiateFaviconUpload)
					r.With(write).Post("/settings/favicon/avatar/complete-upload", deps.Settings.CompleteFaviconUpload)
					r.With(write).Delete("/settings/favicon/avatar", deps.Settings.DeleteFavicon)
				}

				// Cost-display modifiers (currency, dollar markup, ₽ per $). A
				// separate privilege from settings:write — the purchase rate is a
				// company number, and ADMIN keeps branding rights without it.
				// Read is gated too: the response carries the rate. The lists
				// themselves need no endpoint here, the conversion happens in
				// their DTOs.
				if deps.Settings != nil {
					cost := require.Global(iam.ActionSettingsCostWrite)
					r.With(cost).Get("/settings/cost-display", deps.Settings.GetCostDisplay)
					r.With(cost).Put("/settings/cost-display", deps.Settings.UpdateCostDisplay)
				}

				// Error-report delivery: the SMTP server and recipient list
				// that receive the in-app "Report this issue" letters — the
				// one place a report leaves the installation. A separate
				// privilege from settings:write, like the cost display.
				if deps.Feedback != nil {
					fb := require.Global(iam.ActionSettingsFeedbackWrite)
					r.With(fb).Get("/settings/feedback", deps.Feedback.GetSettings)
					r.With(fb).Put("/settings/feedback", deps.Feedback.UpdateSettings)
					r.With(fb).Post("/settings/feedback/test", deps.Feedback.TestSettings)
				}

				// What a person may bring into a dialog from their own disk
				// (migration 000119). The read is open to any signed-in member — the
				// composer needs it to reject a blocked extension before uploading,
				// and the numbers are discoverable by trying anyway — while the write
				// sits on settings.security:write beside the MFA and CIDRS policy: what
				// reaches a sandbox that executes code is a security decision, not a
				// branding one. Pinned in authorization_test.go's open-route ledger.
				if deps.Settings != nil {
					r.Get("/settings/attachment-limits", deps.Settings.GetAttachmentLimits)
					r.With(require.Global(iam.ActionSettingsSecurityWrite)).
						Put("/settings/attachment-limits", deps.Settings.UpdateAttachmentLimits)
				}

				// Embedding provider for the RAG knowledge base (phase 4, 4.1).
				// Read is gated like write: the row says how every KB document in
				// the instance is vectorised, and the test endpoint reaches the
				// admin-supplied endpoint, so it belongs with the root-equivalent
				// instance settings.
				if deps.Embedding != nil {
					emb := require.Global(iam.ActionSettingsWrite)
					r.With(emb).Get("/settings/embedding", deps.Embedding.GetSettings)
					r.With(emb).Put("/settings/embedding", deps.Embedding.UpdateSettings)
					r.With(emb).Post("/settings/embedding/test", deps.Embedding.TestSettings)
				}

				// Meeting providers: the transcription (STT) and protocol (LLM)
				// endpoints are administrator-supplied URLs, so they are gated
				// like the embedding provider. The two blocks are saved
				// separately so editing one never blanks the other.
				if deps.MeetingProviders != nil {
					meetings := require.Global(iam.ActionSettingsWrite)
					r.With(meetings).Get("/settings/meetings", deps.MeetingProviders.GetSettings)
					r.With(meetings).Put("/settings/meetings/stt", deps.MeetingProviders.UpdateSTTSettings)
					r.With(meetings).Post("/settings/meetings/stt/test", deps.MeetingProviders.TestSTTSettings)
					r.With(meetings).Put("/settings/meetings/llm", deps.MeetingProviders.UpdateLLMSettings)
					r.With(meetings).Post("/settings/meetings/llm/test", deps.MeetingProviders.TestLLMSettings)
				}

				// Mail OAuth applications: the client id, the secret and the endpoints
				// this installation sends to Microsoft, Yandex and VK. Administrator-only
				// and workspace-wide, like every other outbound endpoint on this screen —
				// settings:write rather than a mail action, because what is being edited is
				// the installation's registration and not anyone's mailbox.
				if deps.Mail != nil {
					mailSettings := require.Global(iam.ActionSettingsWrite)
					r.With(mailSettings).Get("/settings/mail/oauth", deps.Mail.AdminListOAuthApplications)
					r.With(mailSettings, httpmw.RequireJSONContentType()).Put("/settings/mail/oauth", deps.Mail.AdminPutOAuthApplication)
					r.With(mailSettings).Delete("/settings/mail/oauth/{provider}", deps.Mail.AdminDeleteOAuthApplication)
				}

				// Image generation provider: an OpenAI-compatible endpoint the
				// administrator configures once and every agent uses through the
				// generate_image tool. Gated like the other admin-supplied URLs.
				if deps.ImageProviders != nil {
					images := require.Global(iam.ActionSettingsWrite)
					r.With(images).Get("/settings/image-provider", deps.ImageProviders.GetSettings)
					r.With(images).Put("/settings/image-provider", deps.ImageProviders.UpdateSettings)
					r.With(images).Post("/settings/image-provider/test", deps.ImageProviders.TestSettings)
				}

				// Effective LLM provider/model selection is a separate privilege
				// from general settings: only SUPER_ADMIN holds it by default.
				if deps.LLMCatalog != nil {
					llm := require.Global(iam.ActionSettingsLLMWrite)
					r.With(llm).Get("/settings/llm-catalog", deps.LLMCatalog.GetAdmin)
					r.With(llm).Put("/settings/llm-catalog", deps.LLMCatalog.Update)
				}

				// Which provider the document blocks extract with, and which tiers may
				// read a scan. The same privilege as the catalog above: the row sends
				// paid work to an administrator-chosen endpoint, and the probes reach it.
				// The read is gated too — the row says where every parsed document in the
				// instance goes.
				if deps.DocautoProviders != nil {
					docs := require.Global(iam.ActionSettingsLLMWrite)
					r.With(docs).Get("/settings/docauto-providers", deps.DocautoProviders.GetSettings)
					r.With(docs).Put("/settings/docauto-providers", deps.DocautoProviders.UpdateSettings)
					r.With(docs).Post("/settings/docauto-providers/test", deps.DocautoProviders.TestSettings)
					// One tier at a time, on a synthetic image this server drew: the
					// button never puts a user's document on an endpoint somebody typed.
					r.With(docs).Post("/settings/docauto-providers/recognition-test", deps.DocautoProviders.TestRecognition)
				}

				// Which search engine the agents' web tools ask, and the probe that
				// proves it answers. The same privilege as the two rows above: this one
				// sends the deployment's outbound traffic to an administrator-chosen
				// endpoint, and the test call reaches it. The read is gated too — the row
				// says which provider sees every query every agent types.
				if deps.WebSearchSettings != nil {
					web := require.Global(iam.ActionSettingsLLMWrite)
					r.With(web).Get("/settings/web-search", deps.WebSearchSettings.GetSettings)
					r.With(web).Put("/settings/web-search", deps.WebSearchSettings.UpdateSettings)
					r.With(web).Post("/settings/web-search/test", deps.WebSearchSettings.TestSettings)
				}

				// Which built-in automation blocks the builder offers. SUPER_ADMIN
				// only: disabling a block changes what every project can build.
				if deps.AutomationBlocks != nil {
					blocks := require.Global(iam.ActionSettingsBlocksWrite)
					r.With(blocks).Get("/automation-blocks", deps.AutomationBlocks.List)
					r.With(blocks).Put("/automation-blocks/{blockType}", deps.AutomationBlocks.Update)
				}

				// Login security: MFA requirement, IP allow-lists, and resetting
				// an account's MFA. Root-equivalent — see
				// iam.ActionSettingsSecurityWrite.
				if deps.MFA != nil {
					sec := require.Global(iam.ActionSettingsSecurityWrite)
					r.With(sec).Get("/auth-security", deps.MFA.GetPolicy)
					r.With(sec).Put("/auth-security", deps.MFA.PutPolicy)
					r.With(sec).Get("/users/{userId}/allowed-cidrs", deps.MFA.GetUserCIDRs)
					r.With(sec).Put("/users/{userId}/allowed-cidrs", deps.MFA.PutUserCIDRs)
					r.With(sec).Delete("/users/{userId}/mfa", deps.MFA.ResetUserMFA)
				}

				// SSO / OIDC identity providers. A separate permission from
				// settings:write — see iam.ActionSettingsSSOWrite for
				// why it is root-equivalent. Reads are gated by it too: the
				// list carries each provider's full configuration.
				if deps.SSO != nil {
					sso := require.Global(iam.ActionSettingsSSOWrite)
					r.With(sso).Get("/sso/providers", deps.SSO.ListProviders)
					r.With(sso).Post("/sso/providers", deps.SSO.CreateProvider)
					r.With(sso).Put("/sso/providers/{providerId}", deps.SSO.UpdateProvider)
					r.With(sso).Delete("/sso/providers/{providerId}", deps.SSO.DeleteProvider)
				}
			})

			// IAM role editor helpers — pure functions over the action registry and
			// the attribute schema (no workspace data is read), so any
			// authenticated caller may use them. The one exception is a
			// simulation that names a principal: that exposes the
			// principal's grants and needs roles:read on role/*.
			if deps.Role != nil {
				r.Route("/roles", func(r chi.Router) {
					r.Use(httpmw.Authn(deps.TokenManager, deps.APIKeyAuth))
					r.Use(httpmw.RequireFreshPassword())
					r.Get("/actions", deps.Role.Actions)
					r.Get("/attribute-schema", deps.Role.AttributeSchema)
					r.Post("/validate", deps.Role.Validate)
					r.With(require.SimulateWithPrincipal()).Post("/simulate", deps.Role.Simulate)
				})
			}

			// Projects — collection routes.
			// Registered via r.Group (not r.Route) so these stay in the same
			// routing tree as the "/projects/{projectId}" mount below — chi
			// treats two separate Route()/Mount() calls sharing the "projects"
			// prefix as competing mounts, and the {projectId} one wins even for
			// paths like /projects/workspace-stats, shadowing the static route.
			r.Group(func(r chi.Router) {
				r.Use(httpmw.Authn(deps.TokenManager, deps.APIKeyAuth))
				r.Use(httpmw.RequireConversationActor(deps.Conversations))
				r.Use(httpmw.RequireFreshPassword())
				r.Get("/projects", deps.Project.ListProjects)
				r.Get("/projects/workspace-stats", deps.Project.GetWorkspaceStats)
				r.With(require.Global(iam.ActionProjectsCreate)).Post("/projects", deps.Project.CreateProject)
			})

			// Port forward resolution — how the Interstorm PRO browser extension
			// turns "I'm on host:<port>" into "this is environment X in
			// project Y" before it knows which project-scoped endpoint to
			// call next. Not project-scoped in the URL (the caller doesn't
			// know the project yet); scoped instead to the caller's own
			// accessible projects inside the handler itself (see
			// AnnotationRepository.ResolvePortForward).
			if deps.Annotation != nil {
				r.Group(func(r chi.Router) {
					r.Use(httpmw.Authn(deps.TokenManager, deps.APIKeyAuth))
					r.Use(httpmw.RequireConversationActor(deps.Conversations))
					r.Get("/port-forwards/resolve", deps.Annotation.ResolvePortForward)
				})
			}

			// LLM models, global agents, and global chat — accessible to any
			// authenticated user (human or agent-API-key). Static children
			// ("llm-models", "skill-templates", "me", "chat-sessions",
			// "conversations") are matched before the "{agentId}" wildcard
			// branch — chi, like any radix-tree router, always prefers a
			// literal path segment over a param at the same level, the same
			// way "/projects/workspace-stats" is disambiguated from
			// "/projects/{projectId}" elsewhere in this file.
			if deps.Agent != nil || deps.LLMCatalog != nil {
				r.Route("/agents", func(r chi.Router) {
					r.Use(httpmw.Authn(deps.TokenManager, deps.APIKeyAuth))
					r.Use(httpmw.RequireFreshPassword())
					if deps.LLMCatalog != nil {
						r.Get("/llm-models", deps.LLMCatalog.GetEffective)
					} else {
						r.Get("/llm-models", deps.Agent.GetLLMModels)
					}
					if deps.Agent != nil {
						r.Get("/skill-templates", deps.Agent.ListSkillTemplates)

						// Any authenticated human may browse global agents (to chat
						// with one) — unlike /admin/agents, this is intentionally
						// not permission-gated, so it has its own handler returning
						// only what picking an agent needs. Never mount the admin
						// listing here: an agent's configuration and roles need
						// agents:read.
						r.Get("/", deps.Agent.ListChattableAgents)

						// Agent self-service (authenticated with the agent's
						// own API key) — what the MCP server calls when running as a
						// global agent to populate its own permission map.
						r.Get("/me/global-permissions", deps.Agent.GetMyGlobalPermissions)
						r.Get("/me/projects", deps.Agent.GetMyInvitedProjects)

						// Agent self-service memories — the memory_list / memory_save /
						// memory_delete MCP tools. Gated on the calling agent's own
						// identity (its API key), not on a human's permission: a memory
						// belongs to the agent, and an agent may only touch its own.
						r.Get("/me/memories", deps.Agent.ListMyMemories)
						r.Post("/me/memories", deps.Agent.SaveMyMemory)
						r.Delete("/me/memories/{memoryId}", deps.Agent.DeleteMyMemory)
						// The memory_save_file / get_memory_file MCP tools, under the same
						// self-service rule: the agent's own key is the whole authorization.
						r.Post("/me/memories/files", deps.Agent.SaveMyMemoryFile)
						r.Get("/me/memories/files/{fileId}/content", deps.Agent.GetMyMemoryFileContent)

						// Agent self-service knowledge-base tools — the rag_search /
						// rag_list_documents MCP tools. Same contract as the memories
						// above: the agent's own API key is the whole authorization, and
						// the only bases it can reach are the ones bound to it in kb-db.
						if deps.Rag != nil {
							r.Post("/me/rag/search", deps.Rag.Search)
							r.Get("/me/rag/documents", deps.Rag.ListDocuments)
						}

						// Agent self-service web tools — the web_search / web_fetch /
						// save_page_to_knowledge MCP tools. Same contract again: the agent's
						// own API key is the whole authorization. The outbound call is made
						// by this process rather than by the agent's own code, which is what
						// makes the per-minute and per-day budgets, the result cache and the
						// address guard (internal/platform/netguard) apply to all three
						// planes of execution — chat loop, Goose sandbox, provider CLI —
						// instead of being a suggestion. Two switches gate them: the
						// deployment's row in web_search_settings and the agent's own
						// agents.web_enabled.
						if deps.WebSearch != nil {
							r.Post("/me/web/search", deps.WebSearch.Search)
							r.Post("/me/web/fetch", deps.WebSearch.Fetch)
							// Saving a page is the knowledge base's own link ingest, so it
							// lives under /me/rag with the other base-writing tools: the only
							// bases reachable are the ones bound to this agent.
							r.Post("/me/rag/sources", deps.WebSearch.SaveSource)
						}

						// Agent self-service SQL tools — the sql_list_connections /
						// sql_list_tables / sql_table_schema / sql_query MCP tools. Same
						// contract again: the agent's own API key is the whole
						// authorization, and the service only opens connections bound to
						// that agent and enabled. Statements pass platform/sqlguard first
						// and the answer is capped, so a prompt-injected agent cannot
						// write or dump a table.
						if deps.SQLConn != nil {
							r.Get("/me/sql/connections", deps.SQLConn.MyConnections)
							r.Get("/me/sql/{connectionId}/tables", deps.SQLConn.MyTables)
							r.Get("/me/sql/{connectionId}/columns", deps.SQLConn.MyTableSchema)
							r.Post("/me/sql/{connectionId}/query", deps.SQLConn.MyQuery)
						}

						// Agent self-service 1C tools — the onec_list_connections /
						// onec_list_entities / onec_entity_data MCP tools. Same contract,
						// and every route is a GET: the 1C connector has no write path,
						// so there is no verb here that could change data.
						if deps.Onec != nil {
							r.Get("/me/onec/connections", deps.Onec.MyConnections)
							r.Get("/me/onec/{connectionId}/entities", deps.Onec.MyEntities)
							r.Get("/me/onec/{connectionId}/entities/{entity}/data", deps.Onec.MyEntityData)
						}

						// Agent self-service reads of a conversation by ID (any
						// project, or global) — the read_conversation MCP tool's
						// path when a user attaches a Conversation as chat context.
						// Deliberately separate from the human-facing
						// /projects/{projectId}/conversations and
						// /agents/conversations routes below: both of those
						// authorize against a human member/actor identity a bare
						// agent doesn't have (see
						// agentdom.Service.GetConversationForAgent's doc comment).
						if deps.Conversation != nil {
							r.With(require.ConversationByID("conversationId", iam.ActionConversationsRead)).Get("/me/conversations/{conversationId}", deps.Conversation.GetConversationForAgent)
							r.With(require.ConversationByID("conversationId", iam.ActionConversationsRead)).Get("/me/conversations/{conversationId}/events", deps.Conversation.GetConversationEventsForAgent)

							// Agent self-service file tools тАФ attach_conversation_file /
							// list_conversation_attachments. Deliberately NOT behind
							// require.ConversationByID(conversations:write): agents are not
							// granted that action by default, and the only thing to
							// authorize is the agent's own identity. The service fails
							// closed unless the caller IS the agent this conversation runs
							// as (its agent_id or its sandbox twin) тАФ see
							// agentdom.Service.AuthorizeConversationArtifacts.
							r.Post("/me/conversations/{conversationId}/attachments", deps.Conversation.AttachConversationFileForAgent)
							r.Get("/me/conversations/{conversationId}/attachments", deps.Conversation.ListConversationAttachmentsForAgent)
							// Reading a file's bytes back out — the runner copies them into
							// the sandbox working directory before the turn runs, so the
							// agent sees the user's file as a file. Same agent-identity
							// contract as the two tools above: an agent may read exactly the
							// attachments of the dialog it is answering.
							r.Get("/me/conversations/{conversationId}/attachments/{attachmentId}/content", deps.Conversation.GetConversationAttachmentContentForAgent)
							// generate_image: the provider runs server-side and the result is
							// stored as a regular conversation attachment, so the thread
							// shows it exactly like any other artifact.
							r.Post("/me/conversations/{conversationId}/images", deps.Conversation.GenerateConversationImageForAgent)
						}

						// Global chat — chatting with a global agent from the home
						// page / admin pages, no project context. Any authenticated
						// human may chat with any global agent, same as any project
						// member may chat with a project agent — deliberately not
						// gated behind PermissionConversationsRead (a regular
						// USER-role human has no global conversations.* permission
						// by default, and this chat is meant to be available to
						// every user).
						// Auto mode's resolve step for global chat — ungated like the
						// routes below it (every global agent is a candidate, no
						// per-caller filtering needed — see ResolveGlobalAutoAgent's
						// doc comment).
						r.Post("/resolve-auto", deps.Agent.ResolveGlobalAutoAgent)
						r.Get("/{agentId}/chat-sessions", deps.Agent.ListGlobalChatSessions)
						r.Post("/{agentId}/chat-sessions", deps.Agent.StartGlobalChatSession)
						r.Post("/chat-sessions/{sessionId}/messages", deps.Agent.SendGlobalChatMessage)

						if deps.Conversation != nil {
							r.Get("/conversations", deps.Conversation.ListGlobalConversations)
							r.Get("/conversations/{conversationId}", deps.Conversation.GetGlobalConversation)
							r.Get("/conversations/{conversationId}/events", deps.Conversation.GetGlobalConversationEvents)
							// Conversation artifacts (phase 4.8) — the files an agent
							// produced for this chat, plus the files its owner attached from
							// their own disk. No IAM gate: a workspace dialog is
							// owner_private, and GetGlobalConversation above scopes the row to
							// the caller's own actor account, so reaching the conversation at
							// all is the authorization. Deletion additionally requires the
							// caller to be the account that uploaded the file.
							r.Get("/conversations/{conversationId}/attachments", deps.Conversation.ListGlobalConversationAttachments)
							r.Get("/conversations/{conversationId}/attachments/{attachmentId}/content", deps.Conversation.GetGlobalConversationAttachmentContent)
							r.Post("/conversations/{conversationId}/attachments", deps.Conversation.UploadGlobalConversationAttachment)
							// The direct path past the inline ceiling: the same
							// conversations-owner rule, two JSON endpoints, and the bytes
							// go to the object store instead of here.
							r.Post("/conversations/{conversationId}/attachments/initiate-upload", deps.Conversation.InitiateGlobalConversationAttachmentUpload)
							r.Post("/conversations/{conversationId}/attachments/complete-upload", deps.Conversation.CompleteGlobalConversationAttachmentUpload)
							r.Delete("/conversations/{conversationId}/attachments/{attachmentId}", deps.Conversation.DeleteGlobalConversationAttachment)
							r.Post("/conversations/{conversationId}/stop", deps.Conversation.StopGlobalConversation)
							r.Post("/conversations/{conversationId}/pause", deps.Conversation.PauseGlobalConversation)
							r.Post("/conversations/{conversationId}/heartbeat", deps.Conversation.GlobalConversationHeartbeat)
							r.Post("/conversations/{conversationId}/messages", deps.Conversation.SendGlobalConversationMessage)
							// Replay of the dialog's last turn. Ungated like its neighbors
							// above: a workspace dialog is owner_private and the service
							// resolves the row through GetGlobalConversation, which fails
							// closed for anyone but its owner.
							r.Post("/conversations/{conversationId}/regenerate", deps.Conversation.RegenerateGlobalConversation)
							r.Patch("/conversations/{conversationId}", deps.Conversation.UpdateGlobalConversation)
							r.Delete("/conversations/{conversationId}", deps.Conversation.DeleteGlobalConversation)

							// Workspace "Диалоги" — dialogs that live outside any project.
							// Private to the caller by construction (project_id IS NULL,
							// actor_account_id = caller), so they get the same ungated
							// treatment as global chat above. Created here, then read and
							// continued through the /agents/conversations/{id} routes —
							// a dialog is just a conversation with source_channel 'chat'.
							r.Get("/chat/dialogs", deps.Conversation.ListGlobalChatDialogs)
							r.Post("/chat/dialogs", deps.Conversation.CreateGlobalChatDialog)
						}
					}
				})
			}

			// Single-project routes.
			r.Route("/projects/{projectId}", func(r chi.Router) {
				r.Use(httpmw.Authn(deps.TokenManager, deps.APIKeyAuth))
				r.Use(httpmw.RequireConversationActor(deps.Conversations))
				r.Use(httpmw.RequireFreshPassword())
				r.Use(httpmw.ChangeHead(deps.ChangeHeads))

				// Git: repositories linked through a provider plugin. A credential
				// is minted per use (read and write are separate routes so each
				// declares exactly the action it needs).
				if deps.Git != nil {
					r.With(require.Project(iam.ActionGitRead)).Get("/git/providers", deps.Git.ListProviders)
					// Connections: the credentials (GitHub Apps, access tokens) the
					// project links repositories through. Listing shows the workspace's
					// and the project's own. Creating or deleting a project's own
					// needs git:write and the project-level git.connections:manage;
					// workspace-wide ones are managed under /git/identities with the
					// workspace-level git.identities:manage.
					r.With(require.Project(iam.ActionGitRead)).Get("/git/connections", deps.Git.ListConnections)
					r.With(require.Project(iam.ActionGitWrite), require.Project(iam.ActionGitConnectionsManage)).Post("/git/connections/setup", deps.Git.BeginProjectSetup)
					r.With(require.Project(iam.ActionGitWrite), require.Project(iam.ActionGitConnectionsManage)).Post("/git/connections/setup/complete", deps.Git.CompleteProjectSetup)
					r.With(require.Project(iam.ActionGitWrite), require.Project(iam.ActionGitConnectionsManage)).Delete("/git/connections/{identityId}", deps.Git.DeleteProjectConnection)
					// The repositories a connection sees on the platform, for the
					// link form's picker. It asks the platform with the connection's
					// credential, so it is as gated as linking: git:write.
					r.With(require.Project(iam.ActionGitWrite)).Get("/git/connections/{identityId}/repositories", deps.Git.ListAvailableRepositories)
					// Granting the shared identity access to the owner of a
					// repository this project wants to link (GitHub: installing
					// the App there). The platform decides who may grant; here it
					// takes the same git:write that linking does.
					r.With(require.Project(iam.ActionGitWrite)).Post("/git/access/begin", deps.Git.BeginAccess)
					r.With(require.Project(iam.ActionGitWrite)).Post("/git/access/complete", deps.Git.CompleteAccess)
					// Workflow policy: who may start agent runs, the default responder,
					// the pause switch; and the runs events started.
					r.With(require.Project(iam.ActionGitRead)).Get("/git/settings", deps.Git.GetSettings)
					r.With(require.Project(iam.ActionGitWrite)).Put("/git/settings", deps.Git.PutSettings)
					r.With(require.Project(iam.ActionGitRead)).Get("/git/runs", deps.Git.ListProjectRuns)
					r.Route("/git/repositories", func(r chi.Router) {
						r.With(require.Project(iam.ActionGitRead)).Get("/", deps.Git.ListRepositories)
						// Linking goes through a connection the project can use: a
						// workspace-wide one was made available to every project by
						// whoever holds git.identities:manage, a project's own is its
						// own. git:write is therefore enough.
						r.With(require.Project(iam.ActionGitWrite)).Post("/", deps.Git.LinkRepository)
						r.With(require.Project(iam.ActionGitWrite)).Post("/{repositoryId}/webhook", deps.Git.RegisterWebhook)
						r.With(require.Project(iam.ActionGitWrite)).Post("/{repositoryId}/reconnect", deps.Git.ReconnectRepository)
						r.With(require.Project(iam.ActionGitRead)).Post("/{repositoryId}/credential/read", deps.Git.ReadCredential)
						r.With(require.Project(iam.ActionGitWrite)).Post("/{repositoryId}/credential/write", deps.Git.WriteCredential)

						// Day-to-day work on a linked repository: review, comment,
						// issue and CI. Reads need git:read, writes git:write;
						// approving and merging have their own actions so a role can
						// comment and request changes without satisfying a required
						// review or landing code.
						r.Route("/{repositoryId}", func(r chi.Router) {
							read := require.Project(iam.ActionGitRead)
							write := require.Project(iam.ActionGitWrite)
							// Unlinking lives here, not beside the other /{repositoryId}
							// routes above: mounting this router at "/{repositoryId}" would
							// replace a Delete registered on the same pattern.
							r.With(write).Delete("/", deps.Git.UnlinkRepository)
							r.With(write).Patch("/", deps.Git.UpdateRepository)
							r.With(read).Get("/change-requests/{number}", deps.Git.GetChangeRequest)
							r.With(read).Get("/change-requests/{number}/files", deps.Git.ListChangedFiles)
							r.With(read).Get("/change-requests/{number}/diff", deps.Git.GetDiff)
							r.With(read).Get("/change-requests/{number}/threads", deps.Git.ListThreads)
							r.With(read).Get("/subjects/{kind}/{number}/comments", deps.Git.ListComments)
							r.With(read).Get("/issues", deps.Git.ListIssues)
							r.With(read).Get("/issues/{number}", deps.Git.GetIssue)
							r.With(read).Get("/checks", deps.Git.GetChecks)
							r.With(read).Get("/checks/{checkId}/logs", deps.Git.GetCheckLogs)
							r.With(read).Get("/files", deps.Git.GetFile)
							r.With(read).Get("/code-search", deps.Git.SearchCode)

							r.With(write).Post("/change-requests", deps.Git.OpenChangeRequest)
							r.With(write).Patch("/change-requests/{number}", deps.Git.UpdateChangeRequest)
							r.With(write).Post("/change-requests/{number}/reviews", deps.Git.SubmitReview)
							r.With(require.Project(iam.ActionGitApprove)).Post("/change-requests/{number}/approvals", deps.Git.ApproveChangeRequest)
							r.With(require.Project(iam.ActionGitMerge)).Post("/change-requests/{number}/merge", deps.Git.MergeChangeRequest)
							r.With(write).Post("/change-requests/{number}/reviewers", deps.Git.RequestReviewers)
							r.With(write).Post("/change-requests/{number}/threads/{threadId}/replies", deps.Git.ReplyThread)
							r.With(write).Post("/change-requests/{number}/threads/{threadId}/resolution", deps.Git.ResolveThread)
							r.With(write).Post("/subjects/{kind}/{number}/comments", deps.Git.PostComment)
							r.With(write).Post("/subjects/{kind}/{number}/labels", deps.Git.AddLabels)
							r.With(write).Put("/subjects/{kind}/{number}/assignees", deps.Git.SetAssignees)
							r.With(write).Post("/checks/rerun", deps.Git.RerunChecks)
						})
					})
				}

				r.With(require.ProjectOrWorkspace(iam.ActionProjectsRead)).Get("/", deps.Project.GetProject)
				r.With(require.Project(iam.ActionProjectsWrite)).Patch("/", deps.Project.UpdateProject)
				r.With(require.Project(iam.ActionProjectsDelete)).Delete("/", deps.Project.DeleteProject)
				// Soft section toggles (growth-plan slice E): flip which of the
				// project's optional sections (environments, mail) appear
				// in the sidebar. Merge-only, settings-scoped — same write gate
				// as the project update itself.
				r.With(require.Project(iam.ActionProjectsWrite)).Patch("/sections", deps.Project.UpdateSections)
				// Super admin's access block (migration 000155): the project's kind,
				// the sites module flag and the allow-list of other projects it may
				// write tasks in. These are guarded by projects.access:write, which
				// has no platform root, so it is checked on "*" and only a "*" holder
				// passes — an ordinary admin's projects:write never reaches here.
				r.With(require.Global(iam.ActionProjectsAccessWrite)).Patch("/access", deps.Project.UpdateAccess)
				r.With(require.Global(iam.ActionProjectsAccessWrite)).Get("/cross-access", deps.Project.ListCrossAccess)
				r.With(require.Global(iam.ActionProjectsAccessWrite)).Post("/cross-access", deps.Project.GrantCrossAccess)
				// The same list as the ordinary writing surfaces see it (whether it
				// binds this project, and which projects it names). projects:read and
				// not projects.access:write: a site's members have to be told where the
				// super admin allows its leads and automation blocks to go. Registered
				// before /{targetProjectId} so "targets" is never read as a project id.
				r.With(require.ProjectOrWorkspace(iam.ActionProjectsRead)).Get("/cross-access/targets", deps.Project.ListCrossAccessTargets)
				// The roster behind a grant: who may be named as an assignee and
				// which task types/statuses exist in the target — what a
				// destination in another project has to name. A site project
				// holding the grant reads it under workflows:read; the grant
				// itself is asked inside the handler (CanCrossProject), so a
				// plain project cannot read somebody else's roster here.
				r.With(require.Project(iam.ActionWorkflowsRead)).Get("/cross-access/targets/{targetProjectId}/roster", deps.Project.CrossAccessRoster)
				r.With(require.Global(iam.ActionProjectsAccessWrite)).Delete("/cross-access/{targetProjectId}", deps.Project.RevokeCrossAccess)
				r.With(require.Project(iam.ActionProjectsWrite)).Patch("/jev-config", deps.Project.UpdateJevConfig)
				r.With(require.Project(iam.ActionProjectsWrite)).Post("/jev-config/test", deps.Project.TestJevConfig)

				// Avatar
				r.With(require.Project(iam.ActionProjectsWrite)).Post("/avatar/initiate-upload", deps.Project.InitiateAvatarUpload)
				r.With(require.Project(iam.ActionProjectsWrite)).Post("/avatar/complete-upload", deps.Project.CompleteAvatarUpload)
				r.With(require.Project(iam.ActionProjectsWrite)).Delete("/avatar", deps.Project.DeleteAvatar)

				// Activity log
				r.With(require.Project(iam.ActionProjectActivitiesRead)).Get("/activities", deps.ProjectActivity.ListActivities)

				// Exports — asynchronous dumps of project data. Every route needs
				// project.export, including list/get/download: an export is the
				// whole project in one file, so even seeing that one exists, or
				// fetching it, is gated like requesting it.
				r.Route("/exports", func(r chi.Router) {
					r.With(require.Project(iam.ActionProjectExport)).Post("/", deps.ProjectExport.RequestExport)
					r.With(require.Project(iam.ActionProjectExport)).Get("/", deps.ProjectExport.ListExports)
					r.With(require.Project(iam.ActionProjectExport)).Get("/{exportId}", deps.ProjectExport.GetExport)
					r.With(require.Project(iam.ActionProjectExport)).Get("/{exportId}/download", deps.ProjectExport.DownloadExport)
				})

				// Members
				r.Route("/members", func(r chi.Router) {
					r.With(require.Project(iam.ActionProjectMembersRead)).Get("/", deps.Project.ListMembers)
					// role_ids names the roles the new member (or invited agent) is
					// given: the caller needs roles:assign on each one inside this project.
					r.With(require.Project(iam.ActionProjectMembersWrite), require.AssignNewProjectPrincipalRoles()).Post("/", deps.Project.AddMember)
					r.Get("/me/permissions", deps.Project.GetMyProjectPermissions)
					// Batch form of the line above for per-event authorization in
					// services/realtime: the middleware evaluates each pair as the
					// caller, the handler writes the answers. Gates nothing.
					r.With(httpmw.ProbeAccess(deps.IAM, "projectId")).Post("/me/permissions/check", deps.Project.CheckMyAccess)
					r.With(require.Project(iam.ActionProjectMembersWrite)).Patch("/{memberId}", deps.Project.UpdateMember)
					r.With(require.Project(iam.ActionProjectMembersWrite)).Delete("/{memberId}", deps.Project.RemoveMember)
					if deps.Role != nil {
						// A member's roles within this project (replace-set). Only
						// roles:assign is required, checked on each role added or
						// removed; project.members:write is not.
						r.With(require.Project(iam.ActionProjectMembersRead)).Get("/{memberId}/roles", deps.Role.ListMemberRoles)
						r.With(require.AssignMemberRoles()).Put("/{memberId}/roles", deps.Role.ReplaceMemberRoles)
					}
				})

				// IAM roles owned by the project (plus, for listing and reading, the
				// platform roles that may be attached here). Resources:
				// "project/{projectId}/role/*" (list, create) and
				// ".../role/{roleId}"; saving a policy passes the escalation
				// guard. The helper routes mirror /roles/* and need roles:read
				// on the project.
				if deps.Role != nil {
					r.Route("/roles", func(r chi.Router) {
						r.With(require.ProjectRoleCollection(iam.ActionRolesRead)).Get("/", deps.Role.List)
						r.With(require.ProjectRoleCollection(iam.ActionRolesWrite)).Post("/", deps.Role.Create)
						r.With(require.Project(iam.ActionRolesRead)).Get("/actions", deps.Role.Actions)
						r.With(require.Project(iam.ActionRolesRead)).Get("/attribute-schema", deps.Role.AttributeSchema)
						r.With(require.Project(iam.ActionRolesRead)).Post("/validate", deps.Role.Validate)
						// Naming a principal in the body exposes that principal's
						// workspace-wide grants, so it additionally needs roles:read on
						// role/* (the same rule as POST /roles/simulate); a bare policy
						// can be simulated with project roles:read alone.
						r.With(require.Project(iam.ActionRolesRead), require.SimulateWithPrincipal()).Post("/simulate", deps.Role.Simulate)
						r.With(require.ProjectRole(iam.ActionRolesRead)).Get("/{roleId}", deps.Role.Get)
						r.With(require.ProjectRole(iam.ActionRolesWrite)).Put("/{roleId}", deps.Role.Update)
						r.With(require.ProjectRole(iam.ActionRolesWrite)).Delete("/{roleId}", deps.Role.Delete)
					})
				}

				// Task types — project *schema* (which task types exist).
				// Redefining the type list is gated on
				// project.settings.task_types:write, a different capability
				// from editing a task's own content (see authz.
				// PermissionProjectSettingsTaskTypesWrite's doc comment);
				// viewing it is gated on tasks:read like the type list's own
				// consumer (a task's type badge) rather than a dedicated
				// read permission — no meaningful boundary in seeing what
				// types exist that isn't already crossed by seeing the tasks
				// that use them.
				r.Route("/task-types", func(r chi.Router) {
					r.With(require.Project(iam.ActionTasksRead)).Get("/", deps.Task.ListTaskTypes)
					r.With(require.Project(iam.ActionProjectSettingsTaskTypesWrite)).Post("/", deps.Task.CreateTaskType)
					r.With(require.Project(iam.ActionProjectSettingsTaskTypesWrite)).Patch("/{typeId}", deps.Task.UpdateTaskType)
					r.With(require.Project(iam.ActionProjectSettingsTaskTypesWrite)).Delete("/{typeId}", deps.Task.DeleteTaskType)
					r.With(require.Project(iam.ActionProjectSettingsTaskTypesWrite)).Put("/{typeId}/set-default", deps.Task.SetDefaultTaskType)
				})

				// Task statuses — project *schema* (which statuses exist,
				// their order, which is the default), same split as task
				// types above (view via tasks:read, redefine via
				// project.settings.task_statuses:write). Moving a task
				// *between* existing statuses (PATCH /tasks/{id}, or
				// drag-and-drop via /views/{id}/task-positions below) stays
				// on tasks:write — that's editing a task, not the status
				// list.
				r.Route("/task-statuses", func(r chi.Router) {
					r.With(require.Project(iam.ActionTasksRead)).Get("/", deps.Task.ListTaskStatuses)
					r.With(require.Project(iam.ActionProjectSettingsTaskStatusesWrite)).Post("/", deps.Task.CreateTaskStatus)
					// Static /positions must be registered before /{statusId}.
					r.With(require.Project(iam.ActionProjectSettingsTaskStatusesWrite)).Put("/positions", deps.Task.ReorderTaskStatuses)
					r.With(require.Project(iam.ActionProjectSettingsTaskStatusesWrite)).Patch("/{statusId}", deps.Task.UpdateTaskStatus)
					r.With(require.Project(iam.ActionProjectSettingsTaskStatusesWrite)).Delete("/{statusId}", deps.Task.DeleteTaskStatus)
					r.With(require.Project(iam.ActionProjectSettingsTaskStatusesWrite)).Put("/{statusId}/set-default", deps.Task.SetDefaultTaskStatus)
				})

				// Automation graph — reuses the workflows:read/write permission
				// keys (already seeded on every default/project role) rather
				// than introducing automations.* and a permission-backfill
				// migration.
				if deps.Automation != nil {
					r.Route("/automations", func(r chi.Router) {
						r.With(require.Project(iam.ActionWorkflowsRead)).Get("/", deps.Automation.ListAutomations)
						r.With(require.Project(iam.ActionWorkflowsWrite)).Post("/", deps.Automation.CreateAutomation)
						r.With(require.ProjectEntity("workflow", "automationId", resWorkflow, iam.ActionWorkflowsRead)).Get("/{automationId}", deps.Automation.GetAutomation)
						r.With(require.ProjectEntity("workflow", "automationId", resWorkflow, iam.ActionWorkflowsWrite)).Patch("/{automationId}", deps.Automation.UpdateAutomation)
						r.With(require.ProjectEntity("workflow", "automationId", resWorkflow, iam.ActionWorkflowsWrite)).Delete("/{automationId}", deps.Automation.DeleteAutomation)
						r.With(require.ProjectEntity("workflow", "automationId", resWorkflow, iam.ActionWorkflowsWrite)).Post("/{automationId}/activate", deps.Automation.ActivateAutomation)
						r.With(require.ProjectEntity("workflow", "automationId", resWorkflow, iam.ActionWorkflowsWrite)).Post("/{automationId}/deactivate", deps.Automation.DeactivateAutomation)

						// An authenticated external activation: the same run the
						// token-authenticated webhook starts, reached through
						// workflows:write so the builder's Run button and a
						// server-side caller exercise one path.
						r.With(require.ProjectEntity("workflow", "automationId", resWorkflow, iam.ActionWorkflowsWrite)).Post("/{automationId}/run", deps.Automation.RunAutomation)

						r.With(require.ProjectEntity("workflow", "automationId", resWorkflow, iam.ActionWorkflowsWrite)).Post("/{automationId}/nodes", deps.Automation.AddAutomationNode)
						r.With(require.ProjectEntity("workflow", "automationId", resWorkflow, iam.ActionWorkflowsWrite)).Patch("/{automationId}/nodes/{nodeId}", deps.Automation.UpdateAutomationNode)
						r.With(require.ProjectEntity("workflow", "automationId", resWorkflow, iam.ActionWorkflowsWrite)).Delete("/{automationId}/nodes/{nodeId}", deps.Automation.RemoveAutomationNode)
						r.With(require.ProjectEntity("workflow", "automationId", resWorkflow, iam.ActionWorkflowsRead)).Get("/{automationId}/nodes/{nodeId}/webhook-token", deps.Automation.GetWebhookToken)
						r.With(require.ProjectEntity("workflow", "automationId", resWorkflow, iam.ActionWorkflowsWrite)).Post("/{automationId}/nodes/{nodeId}/webhook-token", deps.Automation.GenerateWebhookToken)

						r.With(require.ProjectEntity("workflow", "automationId", resWorkflow, iam.ActionWorkflowsWrite)).Post("/{automationId}/edges", deps.Automation.AddAutomationEdge)
						r.With(require.ProjectEntity("workflow", "automationId", resWorkflow, iam.ActionWorkflowsWrite)).Delete("/{automationId}/edges/{edgeId}", deps.Automation.RemoveAutomationEdge)

						r.With(require.ProjectEntity("workflow", "automationId", resWorkflow, iam.ActionWorkflowsRead)).Get("/{automationId}/runs", deps.Automation.ListAutomationRuns)
						// One run by id: the read a caller that was handed a
						// run_id polls once its wait window closed.
						r.With(require.ProjectEntity("workflow", "automationId", resWorkflow, iam.ActionWorkflowsRead)).Get("/{automationId}/runs/{runId}", deps.Automation.GetAutomationRun)
						r.With(require.ProjectEntity("workflow", "automationId", resWorkflow, iam.ActionWorkflowsRead)).Get("/{automationId}/runs/{runId}/steps", deps.Automation.ListAutomationRunSteps)

						// The outbound-call journal of this automation's blocks.
						// Metadata (where it went, what status came back, how many
						// repeats were stopped) is run history, so it reads under
						// workflows:read. The callee's answer is not: it has its own
						// route under connections:read, the permission that already
						// covers the credential the call was signed with. Unblocking a
						// row whose outcome is unknown is a write.
						if deps.APICalls != nil {
							r.With(require.Project(iam.ActionWorkflowsRead)).Get("/{automationId}/api-calls", deps.APICalls.List)
							r.With(require.Project(iam.ActionWorkflowsRead)).Get("/{automationId}/api-calls/{callId}", deps.APICalls.Get)
							r.With(require.Project(iam.ActionConnectionsRead)).Get("/{automationId}/api-calls/{callId}/body", deps.APICalls.Body)
							r.With(require.Project(iam.ActionWorkflowsWrite)).Post("/{automationId}/api-calls/{callId}/reset", deps.APICalls.Reset)
						}
					})
					r.With(require.Project(iam.ActionWorkflowsRead)).Get("/automation-dependency-map", deps.Automation.GetAutomationDependencyMap)
					r.With(require.Project(iam.ActionWorkflowsRead)).Get("/automation-plugin-node-types", deps.Automation.ListPluginNodeTypes)
				}

				// Document automation: the forms the two docauto blocks reference and
				// the documents the parse block produces. Gated by the workflows keys
				// for the same reason the automation graph is: a form only exists to
				// be run by a block.
				if deps.Docauto != nil {
					r.Route("/docauto", func(r chi.Router) {
						r.With(require.Project(iam.ActionWorkflowsRead)).Get("/forms", deps.Docauto.ListForms)
						r.With(require.Project(iam.ActionWorkflowsWrite)).Post("/forms", deps.Docauto.CreateForm)
						r.With(require.Project(iam.ActionWorkflowsRead)).Get("/forms/{formId}", deps.Docauto.GetForm)
						r.With(require.Project(iam.ActionWorkflowsWrite)).Patch("/forms/{formId}", deps.Docauto.UpdateForm)
						r.With(require.Project(iam.ActionWorkflowsWrite)).Post("/forms/{formId}/publish", deps.Docauto.PublishForm)

						// Visual markup (the Studio page): the map of the
						// template, its rendered preview, and the edits that
						// write a field's placeholder or a repeat's markers
						// into the file.
						r.With(require.Project(iam.ActionWorkflowsRead)).Get("/forms/{formId}/markup", deps.Docauto.GetFormMarkup)
						r.With(require.Project(iam.ActionWorkflowsRead)).Get("/forms/{formId}/markup/preview", deps.Docauto.GetFormMarkupPreview)
						r.With(require.Project(iam.ActionWorkflowsWrite)).Post("/forms/{formId}/markup/token", deps.Docauto.MarkFormField)
						r.With(require.Project(iam.ActionWorkflowsWrite)).Delete("/forms/{formId}/markup/token", deps.Docauto.UnmarkFormField)
						r.With(require.Project(iam.ActionWorkflowsWrite)).Post("/forms/{formId}/markup/rebind", deps.Docauto.RebindFormField)
						r.With(require.Project(iam.ActionWorkflowsWrite)).Post("/forms/{formId}/markup/repeat", deps.Docauto.MarkFormRepeat)
						r.With(require.Project(iam.ActionWorkflowsWrite)).Delete("/forms/{formId}/markup/repeat", deps.Docauto.UnmarkFormRepeat)
						r.With(require.Project(iam.ActionWorkflowsWrite)).Post("/forms/{formId}/markup/json", deps.Docauto.BindFormFieldPath)
						r.With(require.Project(iam.ActionWorkflowsWrite)).Post("/forms/{formId}/markup/reset", deps.Docauto.ResetFormMarkup)
						// Automatic markup: the guesses the template's own text
						// supports, previewed first and written only on apply.
						r.With(require.Project(iam.ActionWorkflowsRead)).Post("/forms/{formId}/markup/suggest", deps.Docauto.SuggestFormMarkup)
						r.With(require.Project(iam.ActionWorkflowsWrite)).Post("/forms/{formId}/markup/suggest/apply", deps.Docauto.ApplyMarkupSuggestions)

						r.With(require.Project(iam.ActionWorkflowsRead)).Get("/documents/{documentId}", deps.Docauto.GetDocument)
						r.With(require.Project(iam.ActionWorkflowsWrite)).Patch("/documents/{documentId}/values", deps.Docauto.UpdateDocument)
						r.With(require.Project(iam.ActionWorkflowsWrite)).Post("/documents/{documentId}/approve", deps.Docauto.ApproveDocument)
						r.With(require.Project(iam.ActionWorkflowsWrite)).Post("/documents/{documentId}/fill", deps.Docauto.FillDocument)
						r.With(require.Project(iam.ActionWorkflowsWrite)).Post("/documents/{documentId}/verify", deps.Docauto.VerifyDocument)
					})
				}

				// Meetings use project-wide read access. Management actions use the
				// dedicated meetings:write action, so any member the project grants it
				// may start a recording; ending and deleting stay with the organizer.
				if deps.Meeting != nil {
					r.Route("/meetings", func(r chi.Router) {
						r.With(require.Project(iam.ActionProjectsRead)).Get("/capabilities", deps.Meeting.Capabilities)
						r.With(require.Project(iam.ActionProjectsRead)).Get("/", deps.Meeting.List)
						r.With(require.Project(iam.ActionMeetingsWrite)).Post("/", deps.Meeting.Create)
						r.With(require.Project(iam.ActionProjectsRead)).Get("/{meetingId}", deps.Meeting.Get)
						r.With(require.Project(iam.ActionMeetingsWrite)).Patch("/{meetingId}", deps.Meeting.Update)
						r.With(require.Project(iam.ActionMeetingsWrite)).Delete("/{meetingId}", deps.Meeting.Delete)
						r.With(require.Project(iam.ActionMeetingsWrite)).Post("/{meetingId}/cancel", deps.Meeting.Cancel)
						r.With(require.Project(iam.ActionProjectsRead)).Get("/{meetingId}/participants", deps.Meeting.Participants)
						r.With(require.Project(iam.ActionProjectsRead)).Get("/{meetingId}/protocol-attachments", deps.Meeting.ProtocolAttachments)
						r.With(require.Project(iam.ActionProjectsRead)).Post("/{meetingId}/join", deps.Meeting.Join)
						r.With(require.Project(iam.ActionMeetingsWrite)).Post("/{meetingId}/end", deps.Meeting.End)
						r.With(require.Project(iam.ActionMeetingsWrite)).Post("/{meetingId}/recording/start", deps.Meeting.StartRecording)
						r.With(require.Project(iam.ActionMeetingsWrite)).Post("/{meetingId}/recording/stop", deps.Meeting.StopRecording)
						r.With(require.Project(iam.ActionProjectsRead)).Get("/{meetingId}/transcript", deps.Meeting.Transcript)
						r.With(require.Project(iam.ActionMeetingsWrite)).Post("/{meetingId}/transcript/retry", deps.Meeting.RetryTranscription)
						r.With(require.Project(iam.ActionProjectsRead)).Get("/{meetingId}/protocol", deps.Meeting.Protocol)
						// Generating a protocol is an explicit organizer action; it
						// queues work for the protocol worker and answers 202.
						r.With(require.Project(iam.ActionMeetingsWrite)).Post("/{meetingId}/protocol/generate", deps.Meeting.GenerateProtocol)
						r.With(require.Project(iam.ActionMeetingsWrite)).Put("/{meetingId}/protocol", deps.Meeting.UpdateProtocol)
						r.With(require.Project(iam.ActionMeetingsWrite), require.MeetingAttachTask(), require.CrossProjectTasks()).Post("/{meetingId}/attach-to-task", deps.Meeting.AttachToTask)
						r.With(require.Project(iam.ActionProjectsRead)).Get("/{meetingId}/artifacts/{kind}/download-url", deps.Meeting.ArtifactDownloadURL)
						r.With(require.Project(iam.ActionProjectsRead)).Get("/{meetingId}/invites", deps.Meeting.Invites)
						r.With(require.Project(iam.ActionMeetingsWrite)).Post("/{meetingId}/invites", deps.Meeting.CreateInvite)
						r.With(require.Project(iam.ActionMeetingsWrite)).Delete("/{meetingId}/invites/{inviteId}", deps.Meeting.RevokeInvite)
						r.With(require.Project(iam.ActionProjectsRead)).Post("/{meetingId}/invites/{inviteId}/respond", deps.Meeting.RespondToInvite)
					})
				}

				// Meeting protocol templates are project settings: reading them
				// needs project read, editing them is the same authority as any
				// other project setting (projects:write), not meetings:write.
				if deps.Meeting != nil {
					r.Route("/meeting-protocol-templates", func(r chi.Router) {
						r.With(require.Project(iam.ActionProjectsRead)).Get("/", deps.Meeting.ListProtocolTemplates)
						r.With(require.Project(iam.ActionProjectsWrite)).Post("/", deps.Meeting.CreateProtocolTemplate)
						r.With(require.Project(iam.ActionProjectsWrite)).Patch("/{templateId}", deps.Meeting.UpdateProtocolTemplate)
						r.With(require.Project(iam.ActionProjectsWrite)).Delete("/{templateId}", deps.Meeting.DeleteProtocolTemplate)
						r.With(require.Project(iam.ActionProjectsWrite)).Post("/{templateId}/default", deps.Meeting.SetDefaultProtocolTemplate)
					})
				}

				// Sprints
				r.Route("/sprints", func(r chi.Router) {
					r.With(require.Project(iam.ActionSprintsRead)).Get("/", deps.Sprint.ListSprints)
					r.With(require.Project(iam.ActionSprintsWrite)).Post("/", deps.Sprint.CreateSprint)
					r.With(require.ProjectEntity("sprint", "sprintId", resSprint, iam.ActionSprintsRead)).Get("/{sprintId}", deps.Sprint.GetSprint)
					r.With(require.ProjectEntity("sprint", "sprintId", resSprint, iam.ActionSprintsWrite)).Patch("/{sprintId}", deps.Sprint.UpdateSprint)
					r.With(require.ProjectEntity("sprint", "sprintId", resSprint, iam.ActionSprintsWrite)).Delete("/{sprintId}", deps.Sprint.DeleteSprint)
					r.With(require.ProjectEntity("sprint", "sprintId", resSprint, iam.ActionSprintsWrite)).Post("/{sprintId}/complete", deps.Sprint.CompleteSprint)
				})

				// Views — gated on their own views:read/write, not a
				// borrowed sprints:read/write (there was no dedicated
				// permission for the view resource itself before). Moving a
				// *task* within a view (below) stays on tasks.*.
				r.Route("/views", func(r chi.Router) {
					r.With(require.Project(iam.ActionViewsRead)).Get("/", deps.View.ListViews)
					r.With(require.Project(iam.ActionViewsWrite), require.ViewCreate()).Post("/", deps.View.CreateView)
					// Static /positions must be registered before /{viewId}.
					r.With(require.Project(iam.ActionViewsWrite), require.ViewReorderItems()).Put("/positions", deps.View.ReorderViews)
					r.With(require.ProjectEntity("view", "viewId", resView, iam.ActionViewsRead)).Get("/{viewId}", deps.View.GetView)
					r.With(require.ProjectEntity("view", "viewId", resView, iam.ActionViewsWrite)).Patch("/{viewId}", deps.View.UpdateView)
					// Personal (per-user) view config: only needs read access to
					// the view — a viewer may sort/filter their own view without
					// permission to mutate the shared view.
					r.With(require.ProjectEntity("view", "viewId", resView, iam.ActionViewsRead)).Put("/{viewId}/config", deps.View.UpdateMyViewConfig)
					// Clearing a personal override needs no more privilege
					// than setting one.
					r.With(require.ProjectEntity("view", "viewId", resView, iam.ActionViewsRead)).Delete("/{viewId}/config", deps.View.ClearMyViewConfig)
					r.With(require.ProjectEntity("view", "viewId", resView, iam.ActionViewsWrite)).Delete("/{viewId}", deps.View.DeleteView)
					r.With(require.Project(iam.ActionTasksRead)).Get("/{viewId}/task-positions", deps.View.ListTaskPositions)
					r.With(require.Project(iam.ActionTasksWrite), require.TaskPositionItems(), require.CrossProjectTasks()).Put("/{viewId}/task-positions", deps.View.BulkMoveTasks)
					r.With(require.ProjectEntity("task", "taskId", resTask, iam.ActionTasksWrite), require.CrossProjectTasks()).Put("/{viewId}/task-positions/{taskId}", deps.View.MoveTask)
				})

				// Tasks
				r.Route("/tasks", func(r chi.Router) {
					r.With(require.Project(iam.ActionTasksRead)).Get("/", deps.Task.ListTasks)
					r.With(require.Project(iam.ActionTasksRead)).Get("/count", deps.Task.CountTasks)
					r.With(require.Project(iam.ActionTasksRead)).Get("/columns", deps.Task.ListTaskColumns)
					r.With(require.Project(iam.ActionTasksWrite), require.TaskCreate(), require.CrossProjectTasks()).Post("/", deps.Task.CreateTask)
					r.With(require.TaskByNumber(iam.ActionTasksRead)).Get("/by-number/{taskNumber}", deps.Task.GetTaskByNumber)
					r.With(require.ProjectEntity("task", "taskId", resTask, iam.ActionTasksRead)).Get("/{taskId}", deps.Task.GetTask)
					r.With(require.ProjectEntity("task", "taskId", resTask, iam.ActionTasksWrite), require.TaskChange(), require.CrossProjectTasks()).Patch("/{taskId}", deps.Task.UpdateTask)
					r.With(require.ProjectEntity("task", "taskId", resTask, iam.ActionTasksWrite), require.CrossProjectTasks()).Delete("/{taskId}", deps.Task.DeleteTask)

					if deps.Agent != nil {
						r.With(require.ProjectEntity("task", "taskId", resTask, iam.ActionTasksWrite), require.CrossProjectTasks()).Post("/{taskId}/write-with-ai", deps.Agent.WriteTaskDescriptionWithAI)
					}

					// Activities
					r.Route("/{taskId}/activities", func(r chi.Router) {
						r.With(require.ProjectEntity("task", "taskId", resTask, iam.ActionTasksRead)).Get("/", deps.Task.ListTaskActivities)
						r.With(require.ProjectEntity("task", "taskId", resTask, iam.ActionTasksWrite), require.CrossProjectTasks()).Post("/comments", deps.Task.AddComment)
						r.With(require.ProjectEntity("task", "taskId", resTask, iam.ActionTasksWrite), require.CrossProjectTasks()).Patch("/comments/{commentId}", deps.Task.UpdateComment)
						r.With(require.ProjectEntity("task", "taskId", resTask, iam.ActionTasksWrite), require.CrossProjectTasks()).Delete("/comments/{commentId}", deps.Task.DeleteComment)
					})

					// Links
					if deps.Git != nil {
						task := func(a iam.Action) func(http.Handler) http.Handler {
							return require.ProjectEntity("task", "taskId", resTask, a)
						}
						r.With(task(iam.ActionTasksRead)).Get("/{taskId}/git", deps.Git.GetTaskGit)
						// Linking records which request or branch belongs to the task,
						// after asking the platform it exists: changing the task, and
						// reading the repository through the bot. Creating a branch
						// writes to the repository, so it also needs git:write.
						r.With(task(iam.ActionTasksWrite), require.Project(iam.ActionGitRead), require.CrossProjectTasks()).Post("/{taskId}/git/change-requests", deps.Git.LinkTaskChangeRequest)
						r.With(task(iam.ActionTasksWrite), require.Project(iam.ActionGitRead), require.CrossProjectTasks()).Delete("/{taskId}/git/change-requests/{number}", deps.Git.UnlinkTaskChangeRequest)
						r.With(task(iam.ActionTasksWrite), require.Project(iam.ActionGitRead), require.CrossProjectTasks()).Post("/{taskId}/git/branches", deps.Git.LinkTaskBranch)
						r.With(task(iam.ActionTasksWrite), require.Project(iam.ActionGitWrite), require.CrossProjectTasks()).Post("/{taskId}/git/branches/new", deps.Git.CreateTaskBranch)
						r.With(task(iam.ActionTasksWrite), require.Project(iam.ActionGitRead), require.CrossProjectTasks()).Delete("/{taskId}/git/branches", deps.Git.UnlinkTaskBranch)
					}
					r.Route("/{taskId}/links", func(r chi.Router) {
						r.With(require.ProjectEntity("task", "taskId", resTask, iam.ActionTasksRead)).Get("/", deps.Task.ListTaskLinks)
						r.With(require.ProjectEntity("task", "taskId", resTask, iam.ActionTasksWrite)).With(require.TaskLinkTarget(), require.CrossProjectTasks()).Post("/", deps.Task.CreateTaskLink)
						r.With(require.ProjectEntity("task", "taskId", resTask, iam.ActionTasksWrite), require.CrossProjectTasks()).Delete("/{linkId}", deps.Task.DeleteTaskLink)
					})

					// Attachments
					r.Route("/{taskId}/attachments", func(r chi.Router) {
						r.With(require.ProjectEntity("task", "taskId", resTask, iam.ActionTasksRead)).Get("/", deps.Attachment.ListTaskAttachments)
						r.With(require.ProjectEntity("task", "taskId", resTask, iam.ActionTasksWrite), require.CrossProjectTasks()).Post("/initiate-upload", deps.Attachment.InitiateUpload)
						r.With(require.ProjectEntity("task", "taskId", resTask, iam.ActionTasksWrite), require.CrossProjectTasks()).Post("/complete-upload", deps.Attachment.CompleteUpload)
						r.With(require.ProjectEntity("task", "taskId", resTask, iam.ActionTasksRead)).Get("/{attachmentId}", deps.Attachment.GetTaskAttachment)
						r.With(require.ProjectEntity("task", "taskId", resTask, iam.ActionTasksRead)).Get("/{attachmentId}/download-url", deps.Attachment.GetDownloadURL)
						r.With(require.ProjectEntity("task", "taskId", resTask, iam.ActionTasksRead)).Get("/{attachmentId}/content", deps.Attachment.GetAttachmentContent)
						r.With(require.ProjectEntity("task", "taskId", resTask, iam.ActionTasksWrite), require.CrossProjectTasks()).Delete("/{attachmentId}", deps.Attachment.DeleteTaskAttachment)
					})
				})

				// Project-wide task links (e.g. the Gantt view's dependency
				// arrows). The listing is narrowed to links whose two tasks
				// the caller may read, so tasks:read on the project is enough.
				r.With(require.Project(iam.ActionTasksRead)).Get("/task-links", deps.Task.ListProjectTaskLinks)

				// Custom field definitions — project schema, same split as
				// task types/statuses above (view via tasks:read, redefine
				// via project.settings.custom_fields:write).
				r.Route("/custom-fields", func(r chi.Router) {
					r.With(require.Project(iam.ActionTasksRead)).Get("/", deps.Task.ListCustomFieldDefinitions)
					r.With(require.Project(iam.ActionProjectSettingsCustomFieldsWrite)).Post("/", deps.Task.CreateCustomFieldDefinition)
					r.With(require.Project(iam.ActionTasksRead)).Get("/{fieldId}", deps.Task.GetCustomFieldDefinition)
					r.With(require.Project(iam.ActionProjectSettingsCustomFieldsWrite)).Patch("/{fieldId}", deps.Task.UpdateCustomFieldDefinition)
					r.With(require.Project(iam.ActionProjectSettingsCustomFieldsWrite)).Delete("/{fieldId}", deps.Task.DeleteCustomFieldDefinition)
				})

				// Documentation
				r.Route("/docs", func(r chi.Router) {
					// Folders
					r.Route("/folders", func(r chi.Router) {
						r.With(require.Project(iam.ActionDocsRead)).Get("/", deps.Document.ListFolders)
						r.With(require.Project(iam.ActionDocsRead)).Get("/{folderId}/path", deps.Document.GetFolderPath)
						r.With(require.Project(iam.ActionDocsWrite)).Post("/", deps.Document.CreateFolder)
						r.With(require.Project(iam.ActionDocsWrite)).Patch("/{folderId}", deps.Document.UpdateFolder)
						r.With(require.Project(iam.ActionDocsWrite)).Delete("/{folderId}", deps.Document.DeleteFolder)
					})

					// Documents — search (registered before /{docId} so "search"
					// isn't parsed as a document ID)
					r.With(require.Project(iam.ActionDocsRead)).Get("/search", deps.Document.SearchDocuments)

					// Documents — by path (also before /{docId}). The gate
					// can only check the project: the folder and document
					// are known once the path is resolved, and the handler
					// authorizes them then (docs:read on the document,
					// docs:write on the folder or document it writes).
					r.With(require.Project(iam.ActionDocsRead)).Get("/by-path", deps.Document.GetDocumentByPath)
					r.With(require.Project(iam.ActionDocsWrite)).Put("/by-path", deps.Document.PutDocumentByPath)

					// Documents — change feed and batch read (also before /{docId}).
					r.With(require.Project(iam.ActionDocsRead)).Get("/changes", deps.Document.ListChanges)
					r.With(require.Project(iam.ActionDocsRead)).Post("/batch-get", deps.Document.BatchGetDocuments)

					// Documents — collection
					r.With(require.Project(iam.ActionDocsRead)).Get("/", deps.Document.ListDocuments)
					r.With(require.Project(iam.ActionDocsWrite), require.DocCreate()).Post("/", deps.Document.CreateDocument)

					// Documents — single item
					r.Route("/{docId}", func(r chi.Router) {
						r.With(require.ProjectEntity("doc", "docId", resDoc, iam.ActionDocsRead)).Get("/", deps.Document.GetDocument)
						r.With(require.ProjectEntity("doc", "docId", resDoc, iam.ActionDocsWrite), require.DocChange()).Patch("/", deps.Document.UpdateDocument)
						r.With(require.ProjectEntity("doc", "docId", resDoc, iam.ActionDocsWrite)).Delete("/", deps.Document.DeleteDocument)

						// Snapshots
						r.Route("/snapshots", func(r chi.Router) {
							r.With(require.ProjectEntity("doc", "docId", resDoc, iam.ActionDocsRead)).Get("/", deps.Document.ListSnapshots)
							r.With(require.ProjectEntity("doc", "docId", resDoc, iam.ActionDocsRead)).Get("/{snapshotId}", deps.Document.GetSnapshot)
						})

						// Activity log
						r.With(require.ProjectEntity("doc", "docId", resDoc, iam.ActionDocsRead)).Get("/activities", deps.Document.ListActivities)

						// Comments
						r.With(require.ProjectEntity("doc", "docId", resDoc, iam.ActionDocsWrite)).Post("/comments", deps.Document.AddComment)
						r.With(require.ProjectEntity("doc", "docId", resDoc, iam.ActionDocsWrite)).Patch("/comments/{commentId}", deps.Document.UpdateComment)
						r.With(require.ProjectEntity("doc", "docId", resDoc, iam.ActionDocsWrite)).Delete("/comments/{commentId}", deps.Document.DeleteComment)

						// Doc file uploads
						r.With(require.ProjectEntity("doc", "docId", resDoc, iam.ActionDocsWrite)).Post("/files/initiate-upload", deps.DocFile.InitiateDocUpload)
						r.With(require.ProjectEntity("doc", "docId", resDoc, iam.ActionDocsWrite)).Post("/files/complete-upload", deps.DocFile.CompleteDocUpload)
						r.With(require.ProjectEntity("doc", "docId", resDoc, iam.ActionDocsRead)).Get("/files/{fileId}/download-url", deps.DocFile.GetDocFileDownloadURL)
						r.With(require.ProjectEntity("doc", "docId", resDoc, iam.ActionDocsWrite)).Delete("/files/{fileId}", deps.DocFile.DeleteDocFile)
					})
				})

				// Project data connectors: the knowledge bases, SQL databases and
				// 1C publications a project admin owns. They list the
				// workspace-wide rows too, which stay read-only here; the
				// ownership check for the writes is inside the handlers, the
				// same split the docs group uses for its documents.
				if deps.Knowledge != nil {
					r.Route("/knowledge-bases", func(r chi.Router) {
						read := require.Project(iam.ActionConnectionsRead)
						write := require.Project(iam.ActionConnectionsWrite)
						r.With(read).Get("/", deps.Knowledge.ProjectList)
						r.With(write, httpmw.RequireJSONContentType()).Post("/", deps.Knowledge.ProjectCreate)
						r.Route("/{kbId}", func(r chi.Router) {
							r.With(read).Get("/", deps.Knowledge.ProjectGet)
							r.With(write, httpmw.RequireJSONContentType()).Patch("/", deps.Knowledge.ProjectUpdate)
							r.With(write).Delete("/", deps.Knowledge.ProjectDelete)
							r.With(read).Get("/documents", deps.Knowledge.ProjectListDocuments)
							r.With(write).Post("/documents", deps.Knowledge.ProjectUploadDocument)
							r.With(write).Post("/documents/{docId}/reprocess", deps.Knowledge.ProjectReprocessDocument)
							r.With(write).Delete("/documents/{docId}", deps.Knowledge.ProjectDeleteDocument)
							r.With(write, httpmw.RequireJSONContentType()).Post("/sources", deps.Knowledge.ProjectAddSource)
						})
					})
				}
				if deps.SQLConn != nil {
					r.Route("/sql-connections", func(r chi.Router) {
						read := require.Project(iam.ActionConnectionsRead)
						write := require.Project(iam.ActionConnectionsWrite)
						r.With(read).Get("/", deps.SQLConn.ProjectList)
						r.With(write, httpmw.RequireJSONContentType()).Post("/", deps.SQLConn.ProjectCreate)
						r.Route("/{connectionId}", func(r chi.Router) {
							r.With(read).Get("/", deps.SQLConn.ProjectGet)
							r.With(write, httpmw.RequireJSONContentType()).Patch("/", deps.SQLConn.ProjectUpdate)
							r.With(write).Delete("/", deps.SQLConn.ProjectDelete)
							// The test opens a stored address, so it takes the
							// write action like its workspace sibling.
							r.With(write).Post("/test", deps.SQLConn.ProjectTest)
						})
					})
				}
				if deps.Onec != nil {
					r.Route("/onec-connections", func(r chi.Router) {
						read := require.Project(iam.ActionConnectionsRead)
						write := require.Project(iam.ActionConnectionsWrite)
						r.With(read).Get("/", deps.Onec.ProjectList)
						r.With(write, httpmw.RequireJSONContentType()).Post("/", deps.Onec.ProjectCreate)
						r.Route("/{connectionId}", func(r chi.Router) {
							r.With(read).Get("/", deps.Onec.ProjectGet)
							r.With(write, httpmw.RequireJSONContentType()).Patch("/", deps.Onec.ProjectUpdate)
							r.With(write).Delete("/", deps.Onec.ProjectDelete)
							r.With(write).Post("/test", deps.Onec.ProjectTest)
						})
					})
				}
				// Cloud-drive connectors: the same project-owned shape, plus
				// the folder browser the automation node panel reads.
				if deps.Drive != nil {
					r.Route("/drive-connections", func(r chi.Router) {
						read := require.Project(iam.ActionConnectionsRead)
						write := require.Project(iam.ActionConnectionsWrite)
						r.With(read).Get("/", deps.Drive.ProjectList)
						r.With(write, httpmw.RequireJSONContentType()).Post("/", deps.Drive.ProjectCreate)
						r.Route("/{connectionId}", func(r chi.Router) {
							r.With(read).Get("/", deps.Drive.ProjectGet)
							r.With(write, httpmw.RequireJSONContentType()).Patch("/", deps.Drive.ProjectUpdate)
							r.With(write).Delete("/", deps.Drive.ProjectDelete)
							r.With(write).Post("/test", deps.Drive.ProjectTest)
							r.With(write, httpmw.RequireJSONContentType()).Post("/oauth", deps.Drive.ProjectStartConnectionOAuth)
						})
					})
					r.With(require.Project(iam.ActionConnectionsRead)).Get("/drive/browse", deps.Drive.ProjectBrowse)
				}
				// Named secret values the outbound blocks reference. Same shape and
				// the same two actions as every other connector: the list is what the
				// node panel's picker reads, and a value can only be replaced or
				// deleted, never read back.
				if deps.HTTPSecret != nil {
					r.Route("/http-secrets", func(r chi.Router) {
						read := require.Project(iam.ActionConnectionsRead)
						write := require.Project(iam.ActionConnectionsWrite)
						r.With(read).Get("/", deps.HTTPSecret.ProjectList)
						r.With(write, httpmw.RequireJSONContentType()).Post("/", deps.HTTPSecret.ProjectCreate)
						r.Route("/{secretId}", func(r chi.Router) {
							r.With(read).Get("/", deps.HTTPSecret.ProjectGet)
							r.With(write, httpmw.RequireJSONContentType()).Patch("/", deps.HTTPSecret.ProjectUpdate)
							r.With(write).Delete("/", deps.HTTPSecret.ProjectDelete)
						})
					})
				}

				// Mail service desk. Three actions split the way the connector ones are:
				// mail:read shows what is already stored, mail:write answers a request and
				// moves triage, mail:connect touches the mailbox itself. Nothing here has a
				// platform root — see iam/actions.go — so every route is project-gated, and
				// whether the row in the path belongs to that project is the handler's
				// question, answered as "not found" (see handler.MailHandler).
				if deps.Mail != nil {
					r.Route("/mailboxes", func(r chi.Router) {
						read := require.Project(iam.ActionMailRead)
						connect := require.Project(iam.ActionMailConnect)
						r.With(read).Get("/", deps.Mail.ListMailboxes)
						// Connecting an address is a write to the project's
						// connections rather than to its mail, so it takes
						// mail:connect and not mail:write.
						r.With(connect, httpmw.RequireJSONContentType()).Post("/", deps.Mail.CreateMailbox)
						r.Route("/{mailboxId}", func(r chi.Router) {
							r.With(read).Get("/", deps.Mail.GetMailbox)
							r.With(connect, httpmw.RequireJSONContentType()).Patch("/", deps.Mail.UpdateMailbox)
							r.With(connect).Delete("/", deps.Mail.DeleteMailbox)
							r.With(connect, httpmw.RequireJSONContentType()).Put("/status", deps.Mail.SetMailboxStatus)
							// Both of these reach the provider, which is why they
							// are connect rather than read: a mailbox list is
							// something anyone with mail:read may do many times a
							// day, a connection attempt is not.
							r.With(connect).Post("/test", deps.Mail.TestMailbox)
							r.With(connect).Post("/sync", deps.Mail.SyncMailbox)
							r.With(read).Get("/outbox", deps.Mail.ListOutbox)
						})
					})
					r.Route("/mail", func(r chi.Router) {
						read := require.Project(iam.ActionMailRead)
						write := require.Project(iam.ActionMailWrite)
						r.With(read).Get("/threads", deps.Mail.ListThreads)
						r.Route("/threads/{threadId}", func(r chi.Router) {
							r.With(read).Get("/", deps.Mail.GetThread)
							r.With(write, httpmw.RequireJSONContentType()).Patch("/", deps.Mail.UpdateThread)
							// Reading a request clears its badge, which is a write
							// nobody refuses: it takes mail:read, not mail:write,
							// because it says nothing about the request's state.
							r.With(read).Post("/seen", deps.Mail.MarkThreadSeen)
							r.With(write, httpmw.RequireJSONContentType()).Post("/messages", deps.Mail.Reply)
							r.With(write, httpmw.RequireJSONContentType()).Put("/task", deps.Mail.LinkTask)
							r.With(write).Delete("/task", deps.Mail.UnlinkTask)
							// Creating the task is a second capability, and the
							// TaskCreate gate is what keeps a role conditioned on
							// task attributes from being side-stepped through mail.
							r.With(require.Project(iam.ActionMailWrite, iam.ActionTasksWrite), require.TaskCreate(), require.CrossProjectTasks(), httpmw.RequireJSONContentType()).Post("/task", deps.Mail.CreateTask)
						})
						r.With(write, httpmw.RequireJSONContentType()).Post("/send", deps.Mail.Send)
						r.Route("/messages/{messageId}", func(r chi.Router) {
							// A body the store does not have is fetched from the
							// provider, but it is still only reading a letter the
							// caller could already see the header of.
							r.With(read).Post("/body", deps.Mail.FetchBody)
							r.With(read).Get("/attachments", deps.Mail.ListAttachments)
						})
						// Which providers can offer a consent flow here. No client id
						// is carried, so the connect dialog can decide whether to offer
						// the mode without learning the administrator's registration.
						r.With(require.Project(iam.ActionMailConnect)).Get("/oauth-statuses", deps.Mail.OAuthStatuses)
					})
				}

				// Agents
				if deps.Agent != nil {
					r.Route("/agents", func(r chi.Router) {
						r.With(require.Project(iam.ActionAgentsRead)).Get("/", deps.Agent.ListAgents)
						// CreateAgent inserts a project_members row bound to a
						// caller-supplied role_ids (each needs roles:assign), which is a
						// membership-granting operation — so, like the sibling
						// POST /members below, it requires project.members:write
						// in addition to agents:write (GHSA-xxc8-ggm7-vmxp).
						r.With(require.Project(iam.ActionAgentsWrite, iam.ActionProjectMembersWrite), require.AssignNewProjectPrincipalRoles()).Post("/", deps.Agent.CreateAgent)
						r.With(require.AgentUse(iam.ActionAgentsRead)).Get("/{agentId}", deps.Agent.GetAgent)
						r.With(require.AgentManage(iam.ActionAgentsWrite)).Patch("/{agentId}", deps.Agent.UpdateAgent)
						r.With(require.AgentManage(iam.ActionAgentsWrite)).Delete("/{agentId}", deps.Agent.DeleteAgent)

						// Git identity: the agent's own bot on a Git platform. Creating or
						// deleting one touches the platform, so it also needs the
						// workspace-level git.identities:manage.
						if deps.Git != nil {
							// Which Git events start this agent; configuring it is agent configuration.
							r.With(require.AgentUse(iam.ActionAgentsRead)).Get("/{agentId}/git/triggers", deps.Git.ListAgentTriggers)
							r.With(require.AgentManage(iam.ActionAgentsWrite)).Put("/{agentId}/git/triggers/{kind}", deps.Git.SetAgentTrigger)
							r.With(require.AgentUse(iam.ActionAgentsRead)).Get("/{agentId}/git/identity", deps.Git.ListAgentIdentities)
							r.With(require.AgentManage(iam.ActionAgentsWrite), require.Global(iam.ActionGitIdentitiesManage)).Post("/{agentId}/git/identity/setup", deps.Git.BeginAgentSetup)
							r.With(require.AgentManage(iam.ActionAgentsWrite), require.Global(iam.ActionGitIdentitiesManage)).Delete("/{agentId}/git/identity", deps.Git.DeleteAgentIdentity)
							// Install the agent's own identity on one more account: agent
							// configuration plus the project's git:write that linking uses.
							r.With(require.AgentManage(iam.ActionAgentsWrite), require.Project(iam.ActionGitWrite)).Post("/{agentId}/git/identity/access/begin", deps.Git.BeginAgentAccess)
						}

						// ACP local bridge
						r.With(httpmw.RequireJWTAuth(), require.AgentManage(iam.ActionAgentsWrite), require.HoldGlobalAgentRoles(), require.HoldProjectAgentRoles()).Post("/{agentId}/acp-bridge-token", deps.Agent.GenerateACPBridgeToken)
						r.With(require.AgentUse(iam.ActionAgentsRead)).Get("/{agentId}/acp-bridge-status", deps.Agent.GetACPBridgeStatus)
						r.With(httpmw.RequireJWTAuth(), require.AgentManage(iam.ActionAgentsWrite), require.HoldGlobalAgentRoles(), require.HoldProjectAgentRoles()).Post("/{agentId}/mcp-agent-key", deps.Agent.GenerateAgentMCPKey)

						// Provider CLI — Write, not Read: it runs a live probe inside the
						// agent's environment and persists cli_login_verified_at.
						r.With(require.AgentManage(iam.ActionAgentsWrite)).Post("/{agentId}/verify-cli-login", deps.Agent.VerifyCLILogin)

						// Avatar
						r.With(require.AgentManage(iam.ActionAgentsWrite)).Post("/{agentId}/avatar/initiate-upload", deps.Agent.InitiateAvatarUpload)
						r.With(require.AgentManage(iam.ActionAgentsWrite)).Post("/{agentId}/avatar/complete-upload", deps.Agent.CompleteAvatarUpload)
						r.With(require.AgentManage(iam.ActionAgentsWrite)).Delete("/{agentId}/avatar", deps.Agent.DeleteAvatar)

						// Activity feed
						r.With(require.AgentUse(iam.ActionAgentsRead)).Get("/{agentId}/activities", deps.Agent.ListAgentActivities)

						// MCP servers
						r.With(require.AgentUse(iam.ActionAgentsRead)).Get("/{agentId}/mcp-servers", deps.Agent.ListMCPServers)
						r.With(require.AgentManage(iam.ActionAgentsWrite)).Post("/{agentId}/mcp-servers", deps.Agent.AddMCPServer)
						r.With(require.AgentManage(iam.ActionAgentsWrite)).Patch("/{agentId}/mcp-servers/{serverId}", deps.Agent.UpdateMCPServer)
						r.With(require.AgentManage(iam.ActionAgentsWrite)).Delete("/{agentId}/mcp-servers/{serverId}", deps.Agent.DeleteMCPServer)

						// Skills
						r.With(require.AgentUse(iam.ActionAgentsRead)).Get("/{agentId}/skills", deps.Agent.ListSkills)
						r.With(require.AgentManage(iam.ActionAgentsWrite)).Post("/{agentId}/skills", deps.Agent.AddSkill)
						r.With(require.AgentManage(iam.ActionAgentsWrite)).Patch("/{agentId}/skills/{skillId}", deps.Agent.UpdateSkill)
						r.With(require.AgentManage(iam.ActionAgentsWrite)).Delete("/{agentId}/skills/{skillId}", deps.Agent.DeleteSkill)

						// Memories — the project scope of what the agent remembers.
						r.With(require.AgentUse(iam.ActionAgentsRead)).Get("/{agentId}/memories", deps.Agent.ListMemories)
						r.With(require.AgentUse(iam.ActionAgentsWrite)).Post("/{agentId}/memories", deps.Agent.AddMemory)
						r.With(require.AgentUse(iam.ActionAgentsWrite)).Delete("/{agentId}/memories/{memoryId}", deps.Agent.DeleteMemory)
						r.With(require.AgentUse(iam.ActionAgentsWrite)).Post("/{agentId}/memories/files", deps.Agent.AddMemoryWithFiles)
						r.With(require.AgentUse(iam.ActionAgentsRead)).Get("/{agentId}/memories/files/{fileId}/content", deps.Agent.GetMemoryFileContent)
						r.With(require.AgentUse(iam.ActionAgentsWrite)).Delete("/{agentId}/memories/{memoryId}/files/{fileId}", deps.Agent.DeleteMemoryFile)

						// Knowledge bases — the same binding set the global agent's
						// settings edit; a base belongs to the workspace, not to the
						// project the agent happens to live in.
						if deps.Knowledge != nil {
							r.With(require.AgentUse(iam.ActionAgentsRead)).Get("/{agentId}/kb-bindings", deps.Knowledge.ListBindings)
							r.With(require.AgentUse(iam.ActionAgentsWrite)).Put("/{agentId}/kb-bindings", deps.Knowledge.SetBindings)
						}

						// SQL connections — the project agent's half of the same
						// workspace-level binding set.
						if deps.SQLConn != nil {
							r.With(require.AgentUse(iam.ActionAgentsRead)).Get("/{agentId}/sql-bindings", deps.SQLConn.ListBindings)
							r.With(require.AgentUse(iam.ActionAgentsWrite)).Put("/{agentId}/sql-bindings", deps.SQLConn.SetBindings)
						}
						if deps.Onec != nil {
							r.With(require.AgentUse(iam.ActionAgentsRead)).Get("/{agentId}/onec-bindings", deps.Onec.ListBindings)
							r.With(require.AgentUse(iam.ActionAgentsWrite)).Put("/{agentId}/onec-bindings", deps.Onec.SetBindings)
						}

						// Environment variables
						r.With(require.AgentUse(iam.ActionAgentsRead)).Get("/{agentId}/env-vars", deps.Agent.ListEnvVars)
						r.With(require.AgentManage(iam.ActionAgentsWrite)).Post("/{agentId}/env-vars", deps.Agent.AddEnvVar)
						r.With(require.AgentManage(iam.ActionAgentsWrite)).Patch("/{agentId}/env-vars/{envVarId}", deps.Agent.UpdateEnvVar)
						r.With(require.AgentManage(iam.ActionAgentsWrite)).Delete("/{agentId}/env-vars/{envVarId}", deps.Agent.DeleteEnvVar)

						// Chat sessions. A session's messages ARE a conversation, so
						// these are gated on conversations:read/write, not agents.*
						// (which governs the agent entity's own configuration —
						// MCP servers, skills, env vars, etc). Starting a session
						// and sending into one both create/drive a conversation (a
						// real agent turn, possibly inside a live sandbox) — Write,
						// the same tier as every conversation-mutating route below.
						// Auto mode's resolve step — no {agentId} yet (that's the
						// whole point), so it checks the project.
						r.With(require.Project(iam.ActionConversationsWrite)).
							Post("/resolve-auto", deps.Agent.ResolveAutoAgent)
						// require.AgentUse authorizes on
						// project/{projectId}/agent/{agentId}, so a role scoped
						// to one agent applies (see guards). The handlers bind
						// the URL agent to the session/conversation they load.
						r.With(require.AgentUse(iam.ActionConversationsRead)).
							Get("/{agentId}/chat-sessions", deps.Agent.ListChatSessions)
						r.With(require.AgentUse(iam.ActionConversationsWrite), require.ChatEnvironment()).
							Post("/{agentId}/chat-sessions", deps.Agent.StartChatSession)
						r.With(require.AgentUse(iam.ActionConversationsWrite), require.SessionEnvironment()).
							Post("/{agentId}/chat-sessions/{sessionId}/messages", deps.Agent.SendChatMessage)
					})
				}

				// Project-wide annotation search — unlike the annotation
				// routes nested under one specific port forward (below,
				// inside Environments), this searches across every port
				// forward in the project. Backs BlockNote mention search,
				// the agent conversation's attach-context picker, and the
				// MCP list_annotations/get_annotation tools.
				if deps.Annotation != nil {
					r.Route("/annotations", func(r chi.Router) {
						r.With(require.Project(iam.ActionAnnotationsRead)).Get("/", deps.Annotation.SearchInProject)
						r.With(require.ProjectEntity("annotation", "annotationId", resAnnotation, iam.ActionAnnotationsRead)).Get("/{annotationId}", deps.Annotation.GetInProject)
					})
				}

				// Environments (static, long-lived sandboxes — see
				// docs/ai-agent/environment-management.md). Gated on their
				// own dedicated environments:read/write/connect permissions
				// rather than reusing agents:read/write: managing an
				// environment's configuration (Write) is a distinct
				// capability from gaining a live interactive session inside
				// it (Connect — terminal-ticket only), so the two need to be
				// grantable independently.
				if deps.Environment != nil {
					r.Route("/environments", func(r chi.Router) {
						r.With(require.Project(iam.ActionEnvironmentsRead)).Get("/", deps.Environment.ListEnvironments)
						r.With(require.Project(iam.ActionEnvironmentsWrite)).Post("/", deps.Environment.CreateEnvironment)
						r.With(require.Environment(iam.ActionEnvironmentsRead)).Get("/{environmentId}", deps.Environment.GetEnvironment)
						r.With(require.Environment(iam.ActionEnvironmentsWrite)).Patch("/{environmentId}", deps.Environment.UpdateEnvironment)
						r.With(require.Environment(iam.ActionEnvironmentsWrite)).Delete("/{environmentId}", deps.Environment.DeleteEnvironment)

						r.With(require.Environment(iam.ActionEnvironmentsWrite)).Post("/{environmentId}/start", deps.Environment.StartEnvironment)
						r.With(require.Environment(iam.ActionEnvironmentsWrite)).Post("/{environmentId}/stop", deps.Environment.StopEnvironment)
						r.With(require.Environment(iam.ActionEnvironmentsWrite)).Post("/{environmentId}/restart", deps.Environment.RestartEnvironment)
						r.With(require.Environment(iam.ActionEnvironmentsRead)).Post("/{environmentId}/heartbeat", deps.Environment.Heartbeat)
						// Read-gated like Browse/ListFolders above — a live
						// probe, not a mutating action, and the create-agent
						// dialog's own "Verify login" button needs this before
						// the agent (and its own agents:write-gated verify
						// endpoint) exists yet — see EnvironmentHandler.
						// VerifyCLILogin's own doc comment.
						r.With(require.Environment(iam.ActionEnvironmentsRead)).Post("/{environmentId}/verify-cli-login", deps.Environment.VerifyCLILogin)
						// Every {environmentId} route is authorized on
						// project/{projectId}/environment/{environmentId}
						// (require.Environment), so an environment-scoped role
						// applies to all of them.

						// Mints a ticket for agent-runner's live-usage
						// WebSocket (internal/acpbridge/stats.go). Not a
						// mutating action, but it does hand the caller a live
						// feed of what's running inside the container, so it
						// is gated on the environment resource like the rest.
						r.With(require.Environment(iam.ActionEnvironmentsRead)).Post("/{environmentId}/stats-ticket", deps.Environment.StatsTicket)

						// Folders
						r.With(require.Environment(iam.ActionEnvironmentsRead)).Get("/{environmentId}/folders", deps.Environment.ListFolders)
						r.With(require.Environment(iam.ActionEnvironmentsWrite)).Post("/{environmentId}/folders", deps.Environment.AddFolder)
						r.With(require.Environment(iam.ActionEnvironmentsWrite)).Delete("/{environmentId}/folders/{folderId}", deps.Environment.DeleteFolder)
						r.With(require.Environment(iam.ActionEnvironmentsRead)).Get("/{environmentId}/browse", deps.Environment.BrowseFolder)

						// SSH keys — registering/removing a key grants shell
						// access the same way the terminal ticket below does
						// (the ssh command connects as root), so this is
						// gated on Connect, not Write, mirroring
						// TerminalTicket: a Write-only member can configure
						// the environment but shouldn't be able to mint
						// themselves shell access this way, and a
						// Connect-only member gains nothing new here since
						// they can already open a root shell via the
						// browser terminal.
						r.With(require.Environment(iam.ActionEnvironmentsRead)).Get("/{environmentId}/ssh-keys", deps.Environment.ListSSHKeys)
						r.With(require.Environment(iam.ActionEnvironmentsConnect)).Post("/{environmentId}/ssh-keys", deps.Environment.AddSSHKey)
						r.With(require.Environment(iam.ActionEnvironmentsConnect)).Delete("/{environmentId}/ssh-keys/{keyId}", deps.Environment.DeleteSSHKey)

						// Port forwards
						r.With(require.Environment(iam.ActionEnvironmentsRead)).Get("/{environmentId}/port-forwards", deps.Environment.ListPortForwards)
						r.With(require.Environment(iam.ActionEnvironmentsWrite)).Post("/{environmentId}/port-forwards", deps.Environment.AddPortForward)
						r.With(require.Environment(iam.ActionEnvironmentsRead)).
							Get("/{environmentId}/port-forwards/{portForwardId}", deps.Environment.GetPortForward)
						r.With(require.Environment(iam.ActionEnvironmentsWrite)).
							Delete("/{environmentId}/port-forwards/{portForwardId}", deps.Environment.DeletePortForward)

						// Browser terminal — a minted ticket grants an
						// interactive shell inside the environment's
						// container, so this is gated on the dedicated
						// Connect permission, not Write: being able to
						// configure an environment doesn't by itself imply
						// being able to open a shell inside it.
						r.With(require.Environment(iam.ActionEnvironmentsConnect)).Post("/{environmentId}/terminal-ticket", deps.Environment.TerminalTicket)

						// Page annotations — on-page comments pinned via the
						// Interstorm PRO browser extension (apps/extension), created
						// directly against this API from a content script
						// running on the environment's own forwarded preview
						// page (see corsMiddleware's same-hostname branch
						// below for how that's authenticated). Nested under
						// the specific port forward, not the environment
						// directly: a comment belongs to one port forward's
						// running app, and an environment can have several.
						// Resolve is a separate tier from Write, same
						// reasoning as Connect above: triaging/dismissing a
						// comment shouldn't require the ability to author or
						// delete one. Gated on the environment resource
						// (require.Environment), except create-task's
						// tasks:write, which is about the project's tasks and
						// stays a project gate. Routes on one annotation are
						// also authorized on the annotation itself
						// (project/{projectId}/annotation/{annotationId}), so a
						// Deny on it or a role limited to some annotations
						// applies; the two list routes are filtered to the
						// readable annotations in SQL (see AnnotationHandler).
						if deps.Annotation != nil {
							r.Route("/{environmentId}/port-forwards/{portForwardId}/annotations", func(r chi.Router) {
								r.With(require.Environment(iam.ActionAnnotationsRead)).Get("/", deps.Annotation.List)
								// The four POST routes below all decode their
								// body with plain encoding/json, which parses
								// JSON regardless of the declared Content-Type
								// — so httpmw.RequireJSONContentType is what
								// actually makes that header meaningful. These
								// routes are reachable via the SameSite=None
								// domainauth.ScopeAnnotation cookie (see
								// AuthHandler.setAnnotationTokenCookies and
								// httpmw.AnnotationExtensionPathPattern);
								// without this, a cross-site request using a
								// CORS-safelisted Content-Type (e.g.
								// text/plain) would count as a "simple
								// request" under the Fetch spec, skip CORS
								// preflight entirely, and still be parsed —
								// cookie attached — regardless of
								// corsMiddleware's same-hostname check, which
								// only ever gates a *preflighted* request.
								r.With(require.Environment(iam.ActionAnnotationsWrite), httpmw.RequireJSONContentType()).Post("/", deps.Annotation.Create)
								r.With(require.Environment(iam.ActionAnnotationsWrite), httpmw.RequireJSONContentType()).
									Post("/upload-url", deps.Annotation.InitiateScreenshotUpload)
								r.With(require.Environment(iam.ActionAnnotationsRead), require.ProjectEntity("annotation", "annotationId", resAnnotation, iam.ActionAnnotationsRead)).Get("/{annotationId}", deps.Annotation.Get)
								r.With(require.Environment(iam.ActionAnnotationsWrite), require.ProjectEntity("annotation", "annotationId", resAnnotation, iam.ActionAnnotationsWrite), httpmw.RequireJSONContentType()).
									Post("/{annotationId}/complete-upload", deps.Annotation.CompleteScreenshotUpload)
								r.With(require.Environment(iam.ActionAnnotationsRead), require.ProjectEntity("annotation", "annotationId", resAnnotation, iam.ActionAnnotationsRead)).Get("/{annotationId}/screenshot-url", deps.Annotation.GetScreenshotURL)
								r.With(require.Environment(iam.ActionAnnotationsResolve), require.ProjectEntity("annotation", "annotationId", resAnnotation, iam.ActionAnnotationsResolve)).Patch("/{annotationId}/resolve", deps.Annotation.Resolve)
								r.With(require.Environment(iam.ActionAnnotationsResolve), require.ProjectEntity("annotation", "annotationId", resAnnotation, iam.ActionAnnotationsResolve)).Patch("/{annotationId}/reopen", deps.Annotation.Reopen)
								r.With(require.Environment(iam.ActionAnnotationsWrite), require.ProjectEntity("annotation", "annotationId", resAnnotation, iam.ActionAnnotationsWrite), httpmw.RequireJSONContentType()).
									Post("/{annotationId}/comments", deps.Annotation.AddComment)
								r.With(require.Environment(iam.ActionAnnotationsWrite), require.ProjectEntity("annotation", "annotationId", resAnnotation, iam.ActionAnnotationsWrite), require.Project(iam.ActionTasksWrite), require.TaskCreate(), require.CrossProjectTasks(), httpmw.RequireJSONContentType()).
									Post("/{annotationId}/create-task", deps.Annotation.CreateTask)
							})
						}
					})
				}

				// Sites (the project's Astro sites — see the Astro Sites architecture
				// plan): listing, the creation POST both entries funnel through,
				// reading, patching, soft-deleting and the provisioning retry. Gated
				// on their own sites:read/write permissions, project-scoped like
				// environments and connections — and on the project's sites_enabled
				// flag, which only a super admin turns on (migration 000155, see
				// guards.Sites). A closed module answers 403 SITE_MODULE_DISABLED;
				// already published sites and their form intake keep working, since
				// they are served outside this API.
				if deps.Site != nil {
					r.Route("/sites", func(r chi.Router) {
						r.With(require.Sites(iam.ActionSitesRead)).Get("/", deps.Site.ListSites)
						r.With(require.Sites(iam.ActionSitesWrite)).Post("/", deps.Site.CreateSite)
						r.With(require.SiteEntity(iam.ActionSitesRead)).Get("/{siteId}", deps.Site.GetSite)
						r.With(require.SiteEntity(iam.ActionSitesWrite)).Patch("/{siteId}", deps.Site.UpdateSite)
						r.With(require.SiteEntity(iam.ActionSitesWrite)).Delete("/{siteId}", deps.Site.DeleteSite)
						// The provisioning retry — "try again" after a site ended in
						// status error; only errored sites are retryable (the service
						// rejects the rest with SITE_NOT_RETRYABLE).
						r.With(require.SiteEntity(iam.ActionSitesWrite)).Post("/{siteId}/retry", deps.Site.RetrySite)
						// The duplicate (slice L, decision 12): a copy of this
						// site's code and content into a new site with its own
						// environment, domain and lead intake. It creates a
						// site, so it sits on sites:write like the POST.
						r.With(require.SiteEntity(iam.ActionSitesWrite)).Post("/{siteId}/duplicate", deps.Site.DuplicateSite)
						// Import by URL (slice L, decision 13): discovery reads the
						// source's robots.txt and sitemaps, the POST starts the
						// background pass that writes the selected pages into a
						// content collection. Both touch the workspace, so they sit
						// on sites:write; the ledger reads under sites:read.
						r.With(require.SiteEntity(iam.ActionSitesWrite)).Post("/{siteId}/imports/discover", deps.Site.DiscoverSiteImport)
						r.With(require.SiteEntity(iam.ActionSitesWrite)).Post("/{siteId}/imports", deps.Site.StartSiteImport)
						r.With(require.SiteEntity(iam.ActionSitesRead)).Get("/{siteId}/imports", deps.Site.ListSiteImports)
						r.With(require.SiteEntity(iam.ActionSitesRead)).Get("/{siteId}/imports/{importId}", deps.Site.GetSiteImport)
						// Hosting (slice F): the hosting mode selector ('interstorm' |
						// 'external'), the domain and the public URL. It shapes
						// where the site is served from, so it sits on
						// sites:write.
						r.With(require.SiteEntity(iam.ActionSitesWrite)).Patch("/{siteId}/hosting", deps.Site.UpdateSiteHosting)
						// The connect-domain wizard's read (slice F3): DNS
						// instructions for the site's host, the current
						// resolution and the certificate state. A read of the
						// hosting shape, so it sits on sites:read.
						r.With(require.SiteEntity(iam.ActionSitesRead)).Get("/{siteId}/hosting/status", deps.Site.GetSiteDomainStatus)
						// Languages (slice L, decision 15): the site's locale set,
						// written to the row and carried into the workspace's
						// Astro i18n config, so it sits on sites:write.
						r.With(require.SiteEntity(iam.ActionSitesWrite)).Patch("/{siteId}/languages", deps.Site.UpdateSiteLanguages)
						// Branding, themes and favicon (migration 000144): the
						// branding panel's save, the URL proposal and the icon's
						// lifecycle. The save and the favicon writes touch the
						// workspace (brand.mjs + auto-commit), so they sit on
						// sites:write; the icon read is the panel's preview and
						// rides sites:read.
						r.With(require.SiteEntity(iam.ActionSitesWrite)).Put("/{siteId}/branding", deps.Site.SetSiteBranding)
						r.With(require.SiteEntity(iam.ActionSitesWrite)).Post("/{siteId}/branding/propose", deps.Site.ProposeSiteBranding)
						// The site kit (the shared head/footer chrome, the
						// Button/LeadForm components, forms.json and the 'site'
						// collection's wiring): an explicit re-apply of the same
						// pass the branding save and the provisioner run. It
						// writes the workspace and commits, so sites:write.
						r.With(require.SiteEntity(iam.ActionSitesWrite)).Post("/{siteId}/kit/apply", deps.Site.ApplySiteKit)
						// The kit's field manifest (studio stage 3): what the
						// inline editor is allowed to click into, with a label
						// per locale. A read of derived workspace state, so
						// sites:read — an empty answer is a site whose kit
						// carries no manifest, never an error.
						r.With(require.SiteEntity(iam.ActionSitesRead)).Get("/{siteId}/kit/manifest", deps.Site.GetKitManifest)
						r.With(require.SiteEntity(iam.ActionSitesWrite)).Post("/{siteId}/favicon", deps.Site.UploadSiteFavicon)
						r.With(require.SiteEntity(iam.ActionSitesWrite)).Post("/{siteId}/favicon/from-url", deps.Site.SetSiteFaviconFromURL)
						r.With(require.SiteEntity(iam.ActionSitesWrite)).Delete("/{siteId}/favicon", deps.Site.ClearSiteFavicon)
						r.With(require.SiteEntity(iam.ActionSitesRead)).Get("/{siteId}/favicon", deps.Site.GetSiteFavicon)
						// Site fonts (the branding panel's typography section):
						// the package upload, the open-catalog search and the
						// Google import all touch the workspace, so they sit on
						// sites:write; the standard-stack catalog is a plain read.
						r.With(require.SiteEntity(iam.ActionSitesWrite)).Post("/{siteId}/branding/fonts", deps.Site.UploadSiteFonts)
						r.With(require.SiteEntity(iam.ActionSitesWrite)).Post("/{siteId}/branding/fonts/google", deps.Site.AddGoogleFont)
						r.With(require.SiteEntity(iam.ActionSitesWrite)).Delete("/{siteId}/branding/fonts/{familyId}", deps.Site.DeleteSiteFont)
						r.With(require.SiteEntity(iam.ActionSitesWrite)).Get("/{siteId}/branding/fonts/search", deps.Site.SearchSiteFonts)
						r.With(require.SiteEntity(iam.ActionSitesRead)).Get("/{siteId}/branding/fonts/standard", deps.Site.ListStdFontStacks)
						// Site AI documents (migration 000146): the materials the
						// site's AI editing receives as conversation attachments.
						// Uploads, deletes and the attach copy act on the site's
						// curated set, so they sit on sites:write; the reads
						// (list, metadata, raw bytes) follow sites:read.
						r.With(require.SiteEntity(iam.ActionSitesRead)).Get("/{siteId}/ai-documents", deps.Site.ListSiteAIDocuments)
						r.With(require.SiteEntity(iam.ActionSitesWrite)).Post("/{siteId}/ai-documents", deps.Site.UploadSiteAIDocument)
						r.With(require.SiteEntity(iam.ActionSitesRead)).Get("/{siteId}/ai-documents/{docId}", deps.Site.GetSiteAIDocument)
						r.With(require.SiteEntity(iam.ActionSitesRead)).Get("/{siteId}/ai-documents/{docId}/content", deps.Site.GetSiteAIDocumentContent)
						r.With(require.SiteEntity(iam.ActionSitesWrite)).Delete("/{siteId}/ai-documents/{docId}", deps.Site.DeleteSiteAIDocument)
						r.With(require.SiteEntity(iam.ActionSitesWrite)).Post("/{siteId}/ai-documents/{docId}/attach", deps.Site.AttachSiteDocument)
						// The CMS content pipeline (slice B): the schema dump behind
						// the editor's forms, the entry read/write. Refresh and save
						// touch the workspace (bootstrap config, file write,
						// auto-commit), so they sit on sites:write; listing and
						// reading follow the site's own read rule.
						r.With(require.SiteEntity(iam.ActionSitesWrite)).Post("/{siteId}/content/refresh", deps.Site.RefreshContentSchemas)
						r.With(require.SiteEntity(iam.ActionSitesRead)).Get("/{siteId}/content/collections", deps.Site.ListContentCollections)
						r.With(require.SiteEntity(iam.ActionSitesRead)).Get("/{siteId}/content/{collection}/entry", deps.Site.GetContentEntry)
						r.With(require.SiteEntity(iam.ActionSitesWrite)).Put("/{siteId}/content/{collection}/entry", deps.Site.SaveContentEntry)
						// The CMS preview (slice J): brings astro dev up inside the
						// site's environment — it touches the workspace (the dev
						// server, the click-to-edit config patch), so it sits on
						// sites:write like the save.
						r.With(require.SiteEntity(iam.ActionSitesWrite)).Post("/{siteId}/preview", deps.Site.EnsurePreview)
						// The image library (slice J): the site's public/images
						// directory, its per-page folders under
						// public/images/pages, and the .metadata.json details of
						// each. A ?page= query narrows a route to one page's
						// folder; absent is the library's root. Listing reads
						// under sites:read; upload, metadata and delete touch the
						// workspace (and auto-commit), so they sit on sites:write.
						r.With(require.SiteEntity(iam.ActionSitesRead)).Get("/{siteId}/images", deps.Site.ListSiteImages)
						// The thumbnail ride: the browser has no route to the
						// environment filesystem, so the panel fetches the raw
						// bytes (base64) through this read-only endpoint.
						r.With(require.SiteEntity(iam.ActionSitesRead)).Get("/{siteId}/images/{imageName}/content", deps.Site.GetSiteImageContent)
						r.With(require.SiteEntity(iam.ActionSitesWrite)).Post("/{siteId}/images", deps.Site.UploadSiteImage)
						// The AI entry (slice K): generation runs server-side on
						// the admin-configured provider, the finished bytes land
						// through the upload's write + auto-commit path.
						r.With(require.SiteEntity(iam.ActionSitesWrite)).Post("/{siteId}/images/generate", deps.Site.GenerateSiteImage)
						// The agent landing half of "Править с ИИ" (slice K):
						// commits and pushes the whole workspace so the
						// auto-deploy trigger picks the AI edits up.
						r.With(require.SiteEntity(iam.ActionSitesWrite)).Post("/{siteId}/commit", deps.Site.CommitSiteWorkspace)
						r.With(require.SiteEntity(iam.ActionSitesWrite)).Put("/{siteId}/images/{imageName}/metadata", deps.Site.UpdateSiteImageMetadata)
						r.With(require.SiteEntity(iam.ActionSitesWrite)).Delete("/{siteId}/images/{imageName}", deps.Site.DeleteSiteImage)
						// Publish (slice C): the build+ship trigger and the deploy
						// ledger. A publish touches the workspace (astro build) and
						// ships to an external target, so it sits on sites:write;
						// the ledger is the site's own history and reads under
						// sites:read.
						r.With(require.SiteEntity(iam.ActionSitesWrite)).Post("/{siteId}/publish", deps.Site.PublishSite)
						r.With(require.SiteEntity(iam.ActionSitesRead)).Get("/{siteId}/deploys", deps.Site.ListDeploys)
						// The studio header's read (sites studio plan, stage 1): the address
						// the site answers on, whether the workspace is ahead of the live
						// tree and the deploy pass in flight — one pollable row, so it reads
						// under sites:read like the ledger itself.
						r.With(require.SiteEntity(iam.ActionSitesRead)).Get("/{siteId}/publish-status", deps.Site.GetPublishStatus)
						// The rollback (slice G): rebuild from a past successful
						// deploy's commit — it touches the workspace and ships, so
						// it sits on sites:write like the publish itself.
						r.With(require.SiteEntity(iam.ActionSitesWrite)).Post("/{siteId}/deploys/{deployId}/rollback", deps.Site.RollbackDeploy)
						// Leads (slice D): the site's form intake — the webhook node
						// and its runs. Reading the intake provisions it on first
						// call; regenerating the token revokes the old credential, so
						// it sits on sites:write.
						r.With(require.SiteEntity(iam.ActionSitesRead)).Get("/{siteId}/leads", deps.Site.GetLeads)
						r.With(require.SiteEntity(iam.ActionSitesWrite)).Post("/{siteId}/leads/token", deps.Site.RegenerateLeadToken)
						// The routing (slice H): where the site's leads land — it
						// re-provisions the intake, so it sits on sites:write.
						r.With(require.SiteEntity(iam.ActionSitesWrite)).Put("/{siteId}/leads/routing", deps.Site.UpdateLeadRouting)
						// Named forms (migration 000152): the site's whole form
						// set — each with its own field set, webhook node,
						// credential and destination. The /leads routes above
						// stay as the legacy shape over the site's 'main' form.
						// A create/update/delete and the destination/token writes
						// touch the workspace (forms.json + auto-commit), so they
						// sit on sites:write; the listing, the runs journal and
						// the destination picker read under sites:read.
						r.With(require.SiteEntity(iam.ActionSitesRead)).Get("/{siteId}/forms", deps.Site.ListSiteForms)
						r.With(require.SiteEntity(iam.ActionSitesWrite)).Post("/{siteId}/forms", deps.Site.CreateSiteForm)
						// The picker's candidates: the project's automations and
						// the webhook nodes each already has. Static, so it is
						// registered before any {formId} route at this depth.
						r.With(require.SiteEntity(iam.ActionSitesRead)).Get("/{siteId}/forms/destinations", deps.Site.ListFormDestinations)
						r.With(require.SiteEntity(iam.ActionSitesWrite)).Patch("/{siteId}/forms/{formId}", deps.Site.UpdateSiteForm)
						r.With(require.SiteEntity(iam.ActionSitesWrite)).Put("/{siteId}/forms/{formId}/destination", deps.Site.SetFormDestination)
						r.With(require.SiteEntity(iam.ActionSitesWrite)).Post("/{siteId}/forms/{formId}/token", deps.Site.RegenerateFormToken)
						r.With(require.SiteEntity(iam.ActionSitesRead)).Get("/{siteId}/forms/{formId}/runs", deps.Site.ListFormRuns)
						r.With(require.SiteEntity(iam.ActionSitesWrite)).Delete("/{siteId}/forms/{formId}", deps.Site.DeleteSiteForm)
						// Pages (slice 3, studio stage 3): the site's route
						// inventory and one new page's write. The listing joins
						// the kit's 'pages' collection with the .astro files the
						// kit does not own, live inside the environment
						// (sites:read); the create lands a collection entry and
						// auto-commits, so it sits on sites:write like every
						// other workspace write.
						r.With(require.SiteEntity(iam.ActionSitesRead)).Get("/{siteId}/pages", deps.Site.ListSitePages)
						r.With(require.SiteEntity(iam.ActionSitesWrite)).Post("/{siteId}/pages", deps.Site.CreateSitePage)
						// The header and footer toggles of one template page:
						// the flags live in its 'pages' collection entry, the
						// write auto-commits, so it sits on sites:write.
						r.With(require.SiteEntity(iam.ActionSitesWrite)).Patch("/{siteId}/pages/chrome", deps.Site.SetSitePageChrome)
						// The code view behind one page: reading its file text is
						// sites:read; saving it replaces the file and auto-commits,
						// so it sits on sites:write like every other workspace
						// write.
						r.With(require.SiteEntity(iam.ActionSitesRead)).Get("/{siteId}/pages/source", deps.Site.GetSitePageSource)
						r.With(require.SiteEntity(iam.ActionSitesWrite)).Put("/{siteId}/pages/source", deps.Site.SaveSitePageSource)
						// The danger zone's removal of one page: the file the
						// inventory reported is named by ?file=, the unlink
						// auto-commits like every other workspace write, and
						// the page answering the site's root is refused.
						r.With(require.SiteEntity(iam.ActionSitesWrite)).Delete("/{siteId}/pages", deps.Site.DeleteSitePage)
					})
				}

				// Publish targets (slice C) — the destinations a built site can be
				// shipped to (ssh/http). They reuse the connections permissions: a
				// target is a credential-bearing integration exactly like a
				// connector (decision 6 of the architecture plan). Listing shows
				// the workspace-wide rows plus the project's own; creates register
				// project-scoped targets.
				if deps.Site != nil {
					r.Route("/publish-targets", func(r chi.Router) {
						// The module gate, but the connections permissions: a target is
						// a credential-bearing integration (decision 6), and it is only
						// ever reachable from the sites editor.
						read := require.Sites(iam.ActionConnectionsRead)
						write := require.Sites(iam.ActionConnectionsWrite)
						r.With(read).Get("/", deps.Site.ListPublishTargets)
						r.With(write, httpmw.RequireJSONContentType()).Post("/", deps.Site.CreatePublishTarget)
						r.With(write, httpmw.RequireJSONContentType()).Patch("/{targetId}", deps.Site.UpdatePublishTarget)
						r.With(write).Delete("/{targetId}", deps.Site.DeletePublishTarget)
						// The SSH wizard (slice F, variant B): configure the
						// target's web server to serve the site's domain —
						// fingerprint, vhost, reload, certificate. It touches
						// the target server, so it sits on connections:write.
						r.With(write, httpmw.RequireJSONContentType()).Post("/{targetId}/webserver/setup", deps.Site.SetupTargetWebServer)
					})
				}

				// Conversations. Gated on their own conversations:read/write
				// permissions (not agents.*, which governs the agent entity's
				// configuration — see the chat-sessions block above for the
				// same split).
				if deps.Conversation != nil {
					r.Route("/conversations", func(r chi.Router) {
						r.With(require.Project(iam.ActionConversationsRead)).Get("/", deps.Conversation.ListConversations)
						r.With(require.ProjectEntity("conversation", "conversationId", resConversation, iam.ActionConversationsRead)).Get("/{conversationId}", deps.Conversation.GetConversation)
						r.With(require.ProjectEntity("conversation", "conversationId", resConversation, iam.ActionConversationsRead)).Get("/{conversationId}/events", deps.Conversation.ListConversationEvents)
						// Conversation artifacts (phase 4.8) — see the global-chat
						// siblings above. Reading follows the transcript's own
						// conversations:read rule: whoever may read the thread may see
						// the files it produced. Uploading a file of one's own is taking
						// part in the dialog, so it sits on conversations:write; so does
						// removing one, and the service narrows that to the author.
						r.With(require.ProjectEntity("conversation", "conversationId", resConversation, iam.ActionConversationsRead)).Get("/{conversationId}/attachments", deps.Conversation.ListConversationAttachments)
						r.With(require.ProjectEntity("conversation", "conversationId", resConversation, iam.ActionConversationsRead)).Get("/{conversationId}/attachments/{attachmentId}/content", deps.Conversation.GetConversationAttachmentContent)
						r.With(require.ProjectEntity("conversation", "conversationId", resConversation, iam.ActionConversationsWrite)).Post("/{conversationId}/attachments", deps.Conversation.UploadConversationAttachment)
						// A file bigger than the form can carry goes to the object store
						// directly; the gate is the same conversations:write, because
						// taking part in the dialog is what decides it.
						r.With(require.ProjectEntity("conversation", "conversationId", resConversation, iam.ActionConversationsWrite)).Post("/{conversationId}/attachments/initiate-upload", deps.Conversation.InitiateConversationAttachmentUpload)
						r.With(require.ProjectEntity("conversation", "conversationId", resConversation, iam.ActionConversationsWrite)).Post("/{conversationId}/attachments/complete-upload", deps.Conversation.CompleteConversationAttachmentUpload)
						r.With(require.ProjectEntity("conversation", "conversationId", resConversation, iam.ActionConversationsWrite)).Delete("/{conversationId}/attachments/{attachmentId}", deps.Conversation.DeleteConversationAttachment)
						// Put an artifact into a task: reading the transcript is enough on
						// the conversation side, and the task side needs tasks:write. The
						// service links the existing files row (nothing is re-uploaded) and
						// is idempotent, so a repeat returns the attachment it already has.
						r.With(require.ProjectEntity("conversation", "conversationId", resConversation, iam.ActionConversationsRead), require.Project(iam.ActionTasksWrite), require.CrossProjectTasks(), httpmw.RequireJSONContentType()).
							Post("/{conversationId}/attachments/{attachmentId}/attach-to-task", deps.Conversation.AttachConversationAttachmentToTask)
						r.With(require.ProjectEntity("conversation", "conversationId", resConversation, iam.ActionConversationsWrite)).Post("/{conversationId}/stop", deps.Conversation.StopConversation)
						r.With(require.ProjectEntity("conversation", "conversationId", resConversation, iam.ActionConversationsWrite)).Post("/{conversationId}/pause", deps.Conversation.PauseConversation)
						// Heartbeat deliberately stays Read: it's a passive
						// "I'm still watching this" keep-alive (see
						// Service.Heartbeat's doc comment) fired by any open tab,
						// not a control action — a viewer legitimately watching a
						// running conversation shouldn't cause it to idle-timeout
						// out from under them.
						r.With(require.ProjectEntity("conversation", "conversationId", resConversation, iam.ActionConversationsRead)).Post("/{conversationId}/heartbeat", deps.Conversation.Heartbeat)
						// Write, not Read: sending a message resumes/drives the
						// conversation (dispatches a real agent turn), the same
						// capability tier as stop/pause above — a viewer (read
						// only) must not be able to steer a conversation just
						// because they can see it.
						r.With(require.ProjectEntity("conversation", "conversationId", resConversation, iam.ActionConversationsWrite)).Post("/{conversationId}/messages", deps.Conversation.SendConversationMessage)
						// Replay of the last turn — Write tier, same as the message
						// that started it: it dispatches a real agent turn and rewrites
						// what the transcript shows as the answer.
						r.With(require.ProjectEntity("conversation", "conversationId", resConversation, iam.ActionConversationsWrite)).Post("/{conversationId}/regenerate", deps.Conversation.RegenerateConversation)
						// Rename/delete — same Write tier as stop/pause/messages above.
						r.With(require.ProjectEntity("conversation", "conversationId", resConversation, iam.ActionConversationsWrite), httpmw.RequireJSONContentType()).
							Patch("/{conversationId}", deps.Conversation.UpdateConversation)
						r.With(require.ProjectEntity("conversation", "conversationId", resConversation, iam.ActionConversationsWrite)).Delete("/{conversationId}", deps.Conversation.DeleteConversation)
					})

					// "Диалоги" — project-shared dialogs (source_channel 'chat'). Only
					// listing and creation live here: a dialog is an ordinary
					// conversation once it exists (project-shared audience), so its
					// events, replies, rename, stop and delete all go through the
					// /conversations routes above.
					r.With(require.Project(iam.ActionConversationsRead)).Get("/chat/dialogs", deps.Conversation.ListChatDialogs)
					r.With(require.Project(iam.ActionConversationsWrite), httpmw.RequireJSONContentType()).Post("/chat/dialogs", deps.Conversation.CreateChatDialog)
				}
			})

			// Bundled skills — public listing, same policy as /plugins below.
			if deps.Skills != nil {
				r.Group(func(r chi.Router) {
					r.Use(httpmw.OptionalAuthn(deps.TokenManager, deps.APIKeyAuth))
					r.Use(httpmw.RequireFreshPassword())
					r.Get("/skills", deps.Skills.ListSkills)
				})
			}

			// Workspace skill catalog — multi-file skills (a SKILL.md
			// manifest plus scripts, templates and assets) that any agent
			// can attach. Reading is workspace content any signed-in
			// member can see; importing and deleting take the agents:write
			// tier that already governs an agent's own skills.
			if deps.SkillPackages != nil {
				r.Group(func(r chi.Router) {
					r.Use(httpmw.Authn(deps.TokenManager, deps.APIKeyAuth))
					r.Use(httpmw.RequireFreshPassword())
					r.With(require.Global(iam.ActionAgentsRead)).Get("/skill-packages", deps.SkillPackages.List)
					r.With(require.Global(iam.ActionAgentsRead)).Get("/skill-packages/{packageId}", deps.SkillPackages.Get)
					r.With(require.Global(iam.ActionAgentsWrite)).Post("/skill-packages/upload", deps.SkillPackages.Upload)
					r.With(require.Global(iam.ActionAgentsWrite), httpmw.RequireJSONContentType()).Post("/skill-packages/import", deps.SkillPackages.ImportGit)
					// Refresh re-imports a Git skill from its recorded coordinates and
					// answers with the files that changed — the catalog's "update"
					// button (phase 6).
					r.With(require.Global(iam.ActionAgentsWrite)).Post("/skill-packages/{packageId}/refresh", deps.SkillPackages.Refresh)
					r.With(require.Global(iam.ActionAgentsWrite)).Delete("/skill-packages/{packageId}", deps.SkillPackages.Delete)
				})
			}

			// Workspace knowledge bases (phase 4, task 4.5). Reading is open to
			// any signed-in member: the agent settings screen draws its binding
			// checkboxes from this list, and binding a base to an agent takes
			// agents:write on that agent (see the kb-bindings routes). Writes
			// — create, edit, delete, upload, re-process, mirror settings (task
			// 4.6) — take settings:write, the same root-equivalent tier as the
			// embedding provider, because a base is shared by every agent bound
			// to it.
			if deps.Knowledge != nil {
				r.Group(func(r chi.Router) {
					r.Use(httpmw.Authn(deps.TokenManager, deps.APIKeyAuth))
					r.Use(httpmw.RequireFreshPassword())
					kbWrite := require.Global(iam.ActionSettingsWrite)
					r.Get("/knowledge-bases", deps.Knowledge.List)
					r.Get("/knowledge-bases/{kbId}", deps.Knowledge.Get)
					r.Get("/knowledge-bases/{kbId}/documents", deps.Knowledge.ListDocuments)
					r.With(kbWrite, httpmw.RequireJSONContentType()).Post("/knowledge-bases", deps.Knowledge.Create)
					r.With(kbWrite, httpmw.RequireJSONContentType()).Patch("/knowledge-bases/{kbId}", deps.Knowledge.Update)
					r.With(kbWrite).Delete("/knowledge-bases/{kbId}", deps.Knowledge.Delete)
					r.With(kbWrite).Post("/knowledge-bases/{kbId}/documents", deps.Knowledge.UploadDocument)
					r.With(kbWrite).Post("/knowledge-bases/{kbId}/documents/{docId}/reprocess", deps.Knowledge.ReprocessDocument)
					r.With(kbWrite).Delete("/knowledge-bases/{kbId}/documents/{docId}", deps.Knowledge.DeleteDocument)
					// Task 4.6: the mirror switch, a URL source, and the reconcile
					// report. The report is admin-only like the rest of the
					// writes: it counts rows removed across the whole workspace.
					r.With(kbWrite, httpmw.RequireJSONContentType()).Put("/knowledge-bases/{kbId}/sync", deps.Knowledge.SaveSyncSettings)
					r.With(kbWrite, httpmw.RequireJSONContentType()).Post("/knowledge-bases/{kbId}/sources", deps.Knowledge.AddSource)
					r.With(kbWrite).Get("/knowledge-sync/report", deps.Knowledge.SyncReport)
					r.With(kbWrite).Post("/knowledge-sync/reconcile", deps.Knowledge.RunReconcile)
				})
			}

			// Workspace SQL data connectors (phase 5, task 5.1). Same shape as
			// the knowledge bases above: reading is open to any signed-in member
			// because the agent settings form draws its binding checkboxes from
			// the list, binding takes agents:write on that agent, and every
			// write — including the connection test, which opens an
			// administrator-chosen address — takes settings:write.
			if deps.SQLConn != nil {
				r.Group(func(r chi.Router) {
					r.Use(httpmw.Authn(deps.TokenManager, deps.APIKeyAuth))
					r.Use(httpmw.RequireFreshPassword())
					sqlWrite := require.Global(iam.ActionSettingsWrite)
					r.Get("/sql-connections", deps.SQLConn.List)
					r.Get("/sql-connections/{connectionId}", deps.SQLConn.Get)
					r.With(sqlWrite, httpmw.RequireJSONContentType()).Post("/sql-connections", deps.SQLConn.Create)
					r.With(sqlWrite, httpmw.RequireJSONContentType()).Patch("/sql-connections/{connectionId}", deps.SQLConn.Update)
					r.With(sqlWrite).Delete("/sql-connections/{connectionId}", deps.SQLConn.Delete)
					r.With(sqlWrite).Post("/sql-connections/{connectionId}/test", deps.SQLConn.Test)
				})
			}

			// Workspace 1C data connectors (phase 5, task 5.4). Same shape as
			// the SQL block above: reading is open to any signed-in member
			// because the agent settings form draws its binding checkboxes from
			// the list, binding takes agents:write on that agent, and every write
			// — including the connection test, which calls an administrator-
			// chosen address — takes settings:write.
			if deps.Onec != nil {
				r.Group(func(r chi.Router) {
					r.Use(httpmw.Authn(deps.TokenManager, deps.APIKeyAuth))
					r.Use(httpmw.RequireFreshPassword())
					onecWrite := require.Global(iam.ActionSettingsWrite)
					r.Get("/onec-connections", deps.Onec.List)
					r.Get("/onec-connections/{connectionId}", deps.Onec.Get)
					r.With(onecWrite, httpmw.RequireJSONContentType()).Post("/onec-connections", deps.Onec.Create)
					r.With(onecWrite, httpmw.RequireJSONContentType()).Patch("/onec-connections/{connectionId}", deps.Onec.Update)
					r.With(onecWrite).Delete("/onec-connections/{connectionId}", deps.Onec.Delete)
					r.With(onecWrite).Post("/onec-connections/{connectionId}/test", deps.Onec.Test)
				})
			}

			// Workspace cloud-drive connectors. Reading is open to any
			// signed-in member because the automation node panel draws its
			// connector choice from the list; every connector write — the
			// consent link included, since it grants an account — takes
			// settings:write. The member's own accounts are the caller's and
			// take no workspace permission; the signed consent state is what
			// authorizes the finish call.
			if deps.Drive != nil {
				r.Group(func(r chi.Router) {
					r.Use(httpmw.Authn(deps.TokenManager, deps.APIKeyAuth))
					r.Use(httpmw.RequireFreshPassword())
					driveWrite := require.Global(iam.ActionSettingsWrite)
					r.Get("/drive/connections", deps.Drive.List)
					r.Get("/drive/connections/{connectionId}", deps.Drive.Get)
					r.With(driveWrite, httpmw.RequireJSONContentType()).Post("/drive/connections", deps.Drive.Create)
					r.With(driveWrite, httpmw.RequireJSONContentType()).Patch("/drive/connections/{connectionId}", deps.Drive.Update)
					r.With(driveWrite).Delete("/drive/connections/{connectionId}", deps.Drive.Delete)
					r.With(driveWrite).Post("/drive/connections/{connectionId}/test", deps.Drive.Test)
					r.With(driveWrite, httpmw.RequireJSONContentType()).Post("/drive/connections/{connectionId}/oauth", deps.Drive.StartConnectionOAuth)

					r.Get("/drive/accounts", deps.Drive.ListAccounts)
					r.With(httpmw.RequireJSONContentType()).Post("/drive/accounts", deps.Drive.ConnectAccount)
					r.Delete("/drive/accounts/{accountId}", deps.Drive.DeleteAccount)
					r.With(httpmw.RequireJSONContentType()).Post("/drive/accounts/oauth", deps.Drive.StartAccountOAuth)
					r.With(httpmw.RequireJSONContentType()).Post("/drive/oauth/finish", deps.Drive.FinishOAuth)

					r.Get("/drive/browse", deps.Drive.Browse)
				})
			}

			// Workspace secret values. Reading the list is open to any signed-in
			// member, because a project's node panel offers the shared rows in its
			// picker; nothing here returns a value, so what a member can read is a
			// name and a reference string. Writing one takes settings:write, the
			// same gate that already covers a workspace 1C or SQL credential.
			if deps.HTTPSecret != nil {
				r.Group(func(r chi.Router) {
					r.Use(httpmw.Authn(deps.TokenManager, deps.APIKeyAuth))
					r.Use(httpmw.RequireFreshPassword())
					secretWrite := require.Global(iam.ActionSettingsWrite)
					r.Get("/http-secrets", deps.HTTPSecret.List)
					r.Get("/http-secrets/{secretId}", deps.HTTPSecret.Get)
					r.With(secretWrite, httpmw.RequireJSONContentType()).Post("/http-secrets", deps.HTTPSecret.Create)
					r.With(secretWrite, httpmw.RequireJSONContentType()).Patch("/http-secrets/{secretId}", deps.HTTPSecret.Update)
					r.With(secretWrite).Delete("/http-secrets/{secretId}", deps.HTTPSecret.Delete)
				})
			}

			// Plugin bundle files (frontend / MCP / skills) — public static
			// assets, exactly what the gateway serves from disk in local mode.
			// Only reachable by the gateway in PLUGINS_STORE=s3 mode, where the
			// bucket is private.
			if deps.PluginAssets != nil {
				r.Get("/plugin-assets/{kind}/{name}/*", deps.PluginAssets.Serve)
			}

			// Plugin routes
			if deps.Plugin != nil {
				// Public listing — optional auth
				r.Group(func(r chi.Router) {
					r.Use(httpmw.OptionalAuthn(deps.TokenManager, deps.APIKeyAuth))
					r.Use(httpmw.RequireFreshPassword())
					r.Get("/plugins", deps.Plugin.ListPlugins)
				})

				// Plugin proxy — no authentication enforced at router level;
				// per-route middleware policy is applied inside ProxyRequest.
				r.Handle("/plugins/{pluginId}/*", http.HandlerFunc(deps.Plugin.ProxyRequest))

				// Admin plugin management
				// Gated on plugins:read/write (previously borrowed
				// users:write as a rough "is this someone important" proxy
				// — there was no dedicated permission for plugin
				// management).
				r.Route("/admin/plugins", func(r chi.Router) {
					r.Use(httpmw.Authn(deps.TokenManager, deps.APIKeyAuth))
					r.Use(httpmw.RequireFreshPassword())
					r.With(require.Global(iam.ActionPluginsRead)).Get("/marketplace", deps.Plugin.ListMarketplacePlugins)
					r.With(require.Global(iam.ActionPluginsWrite)).Post("/marketplace/install", deps.Plugin.InstallMarketplacePlugin)
					r.With(require.Global(iam.ActionPluginsWrite)).Post("/", deps.Plugin.InstallPlugin)
					r.With(require.Global(iam.ActionPluginsWrite)).Patch("/{pluginId}", deps.Plugin.UpdatePlugin)
					r.With(require.Global(iam.ActionPluginsWrite)).Post("/{pluginId}/upgrade", deps.Plugin.UpgradeMarketplacePlugin)
					r.With(require.Global(iam.ActionPluginsWrite)).Delete("/{pluginId}", deps.Plugin.DeletePlugin)
				})

				// Admin extension settings
				r.Route("/admin/plugin-extension-settings", func(r chi.Router) {
					r.Use(httpmw.Authn(deps.TokenManager, deps.APIKeyAuth))
					r.Use(httpmw.RequireFreshPassword())
					r.Use(require.Global(iam.ActionPluginsWrite))
					r.Patch("/", deps.Plugin.UpdateExtensionSetting)
				})
			}

			// Automation webhook receiver — registered outside the
			// authenticated /projects/{projectId} group (same reasoning as
			// the plugin proxy above): the caller is an external system, not
			// a logged-in user, so it authenticates with its own secret
			// token (X-Webhook-Token header) checked inline by the handler
			// rather than router-level session/API-key middleware.
			//
			// Rate-limited per client IP because the token is the only thing
			// between an anonymous caller and a graph that sends mail or bills a
			// model: a node's secret can leak, and a budget sized for an
			// integrator's retry storm is far cheaper than an unthrottled loop.
			if deps.Automation != nil {
				r.With(authLimit(60*deps.AuthRateLimit)).Post("/webhooks/automations/{nodeId}", deps.Automation.ReceiveWebhook)
			}

			// Git platform webhooks — public for the same reason: the caller
			// is the Git platform. The delivery is verified by the provider
			// plugin (signature over the body, secret held by the plugin) and
			// {endpointKey} only selects which identity to verify against.
			if deps.Git != nil {
				// Per client IP, with a budget sized for the platform's few
				// delivery addresses rather than for a person typing a password.
				r.With(authLimit(60*deps.AuthRateLimit)).Post("/git/webhooks/{endpointKey}", deps.Git.ReceiveWebhook)

				// The instance's bot identities on Git platforms. A group, not
				// a /git sub-router, so it sits beside the public webhook route
				// above instead of shadowing it. Creating one creates an app or
				// bot on the platform, so every route needs the workspace-level
				// git.identities:manage.
				r.Group(func(r chi.Router) {
					r.Use(httpmw.Authn(deps.TokenManager, deps.APIKeyAuth))
					r.Use(httpmw.RequireFreshPassword())
					manage := require.Global(iam.ActionGitIdentitiesManage)
					r.With(manage).Get("/git/providers", deps.Git.ListProviders)
					r.With(manage).Get("/git/identities", deps.Git.ListIdentities)
					r.With(manage).Post("/git/identities/setup", deps.Git.BeginSetup)
					r.With(manage).Post("/git/identities/setup/complete", deps.Git.CompleteSetup)
					r.With(manage).Delete("/git/identities/{identityId}", deps.Git.DeleteIdentity)
				})
			}
		})
	})

	return r
}

// statusRecorder wraps http.ResponseWriter to capture the response status code.
type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (sr *statusRecorder) WriteHeader(code int) {
	sr.status = code
	sr.ResponseWriter.WriteHeader(code)
}

// requestIDMiddleware attaches a UUID request ID to every request context and
// response header.
func requestIDMiddleware() func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			id := r.Header.Get("X-Request-ID")
			if id == "" {
				id = uuid.NewString()
			}
			ctx := httpx.WithRequestID(r.Context(), id)
			w.Header().Set("X-Request-ID", id)
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

// loggerMiddleware logs method, path, status, and latency via slog.
func loggerMiddleware(log *slog.Logger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			start := time.Now()
			sr := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
			next.ServeHTTP(sr, r)
			log.Info("http",
				"method", r.Method,
				"path", r.URL.Path,
				"status", sr.status,
				"latency_ms", time.Since(start).Milliseconds(),
				"request_id", httpx.RequestIDFromContext(r.Context()),
			)
		})
	}
}

// corsMiddleware sets CORS headers per the given allow-list. An empty list,
// or a list containing "*", reflects Access-Control-Allow-Origin: * for
// every request (the historical default — permissive, tighten in production
// by setting CORS_ORIGINS). Otherwise only an exact-match Origin gets
// Access-Control-Allow-Origin echoed back; everything else gets no CORS
// headers at all, so the browser blocks the response.
//
// One narrow exception, checked before either of those: a request whose
// Origin has the same hostname as this server's own Host header (port
// ignored) *and* whose path matches httpmw.AnnotationExtensionPathPattern
// gets its exact Origin echoed back with Access-Control-Allow-Credentials:
// true, regardless of CORS_ORIGINS. This is what lets the Interstorm PRO browser
// extension's content script — running directly on a forwarded environment
// port, e.g. interstorm.example.com:31842 — call this API with `credentials:
// "include"` and actually have a token attached: cookies are scoped by
// hostname, not by port, so the browser already holds one there. Which
// token depends on scheme, though: SameSite ignores port but NOT scheme
// (modern browsers' "Schemeful Same-Site"), so access_token/refresh_token
// (SameSite=Lax/Strict) only ride along when the forwarded port happens to
// share the Interstorm PRO app's own scheme; the domainauth.ScopeAnnotation pair
// (SameSite=None — see AuthHandler.setAnnotationTokenCookies) is what
// covers the far more common case where it doesn't. Either way, without
// this branch the *response* would still be blocked from the extension's
// own JS by CORS, cookies notwithstanding.
//
// The path check matters as much as the hostname check: the forwarded port
// serves the *user's own dev app*, not code Interstorm PRO controls, so any script
// running there — not just the extension's content script — can make this
// exact same credentialed request. Scoping the exception to
// httpmw.AnnotationExtensionPathPattern means that page can, at most, act
// on page annotations (and read its own port-forward's identity) on the
// caller's behalf; without this scoping it would get free, ambient,
// full-API access to every account the caller happens to be signed in as
// (projects, tasks, docs, admin routes, ...) just because they had that
// page open — and for a ScopeAnnotation token specifically,
// middleware.applyAuthn enforces the exact same path restriction
// independently of CORS, so it's held even if this Origin check were ever
// loosened. Also can't be widened by CORS_ORIGINS — the pattern is fixed at
// compile time, not configuration.
func corsMiddleware(allowedOrigins []string) func(http.Handler) http.Handler {
	allowAll := len(allowedOrigins) == 0
	allowed := make(map[string]bool, len(allowedOrigins))
	for _, o := range allowedOrigins {
		if o == "*" {
			allowAll = true
			break
		}
		allowed[o] = true
	}

	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			origin := r.Header.Get("Origin")
			switch {
			case origin != "" && sameHostnameOrigin(origin, r.Host) &&
				httpmw.AnnotationExtensionPathPattern.MatchString(r.URL.Path):
				w.Header().Set("Access-Control-Allow-Origin", origin)
				w.Header().Set("Access-Control-Allow-Credentials", "true")
				w.Header().Set("Vary", "Origin")
			case allowAll:
				w.Header().Set("Access-Control-Allow-Origin", "*")
			case origin != "" && allowed[origin]:
				w.Header().Set("Access-Control-Allow-Origin", origin)
				w.Header().Set("Vary", "Origin")
			}
			w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PATCH, DELETE, OPTIONS")
			w.Header().Set("Access-Control-Allow-Headers", "Authorization, Content-Type, X-Request-ID")

			if r.Method == http.MethodOptions {
				w.WriteHeader(http.StatusNoContent)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// sameHostnameOrigin reports whether origin (a request's Origin header,
// e.g. "https://interstorm.example.com:31842") has the same hostname as host (a
// request's Host header, e.g. "interstorm.example.com" or "interstorm.example.com:443")
// — ignoring port on both sides, and ignoring scheme entirely (a cookie's
// Secure flag, not this check, is what actually gates whether it's ever
// sent over plain HTTP in the first place). An unparseable origin never
// matches.
func sameHostnameOrigin(origin, host string) bool {
	u, err := url.Parse(origin)
	if err != nil || u.Hostname() == "" {
		return false
	}
	reqHost := host
	if h, _, err := net.SplitHostPort(host); err == nil {
		reqHost = h
	}
	return u.Hostname() == reqHost
}
