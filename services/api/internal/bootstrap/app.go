// Package bootstrap wires up all application dependencies and exposes a
// runnable *App.
package bootstrap

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"os/exec"
	"time"

	"github.com/google/uuid"

	"github.com/InterstormPRO/interstorm/services/api/internal/bootstrap/defaultroles"
	"github.com/InterstormPRO/interstorm/services/api/internal/config"
	userdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/user"
	websearchdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/websearch"
	"github.com/InterstormPRO/interstorm/services/api/internal/events"
	"github.com/InterstormPRO/interstorm/services/api/internal/ingest"
	"github.com/InterstormPRO/interstorm/services/api/internal/platform/authz/iam"
	"github.com/InterstormPRO/interstorm/services/api/internal/platform/cache"
	platformcaddy "github.com/InterstormPRO/interstorm/services/api/internal/platform/caddy"
	"github.com/InterstormPRO/interstorm/services/api/internal/platform/database"
	platformdocauto "github.com/InterstormPRO/interstorm/services/api/internal/platform/docauto"
	"github.com/InterstormPRO/interstorm/services/api/internal/platform/docworker"
	platformdrive "github.com/InterstormPRO/interstorm/services/api/internal/platform/drive"
	"github.com/InterstormPRO/interstorm/services/api/internal/platform/kbdb"
	livekitadapter "github.com/InterstormPRO/interstorm/services/api/internal/platform/livekit"
	"github.com/InterstormPRO/interstorm/services/api/internal/platform/llm"
	"github.com/InterstormPRO/interstorm/services/api/internal/platform/logger"
	"github.com/InterstormPRO/interstorm/services/api/internal/platform/messaging"
	"github.com/InterstormPRO/interstorm/services/api/internal/platform/netguard"
	"github.com/InterstormPRO/interstorm/services/api/internal/platform/officeconvert"
	pluginrt "github.com/InterstormPRO/interstorm/services/api/internal/platform/plugin"
	"github.com/InterstormPRO/interstorm/services/api/internal/platform/secret"
	jwttoken "github.com/InterstormPRO/interstorm/services/api/internal/platform/token"
	platformwebserver "github.com/InterstormPRO/interstorm/services/api/internal/platform/webserver"
	pgRepo "github.com/InterstormPRO/interstorm/services/api/internal/repository/postgres"
	redisRepo "github.com/InterstormPRO/interstorm/services/api/internal/repository/redis"
	activitysvc "github.com/InterstormPRO/interstorm/services/api/internal/service/activity"
	agentsvc "github.com/InterstormPRO/interstorm/services/api/internal/service/agent"
	annotationsvc "github.com/InterstormPRO/interstorm/services/api/internal/service/annotation"
	apikeysvc "github.com/InterstormPRO/interstorm/services/api/internal/service/apikey"
	attachmentsvc "github.com/InterstormPRO/interstorm/services/api/internal/service/attachment"
	authsvc "github.com/InterstormPRO/interstorm/services/api/internal/service/auth"
	automationsvc "github.com/InterstormPRO/interstorm/services/api/internal/service/automation"
	docsvc "github.com/InterstormPRO/interstorm/services/api/internal/service/doc"
	docautosvc "github.com/InterstormPRO/interstorm/services/api/internal/service/docauto"
	drivesvc "github.com/InterstormPRO/interstorm/services/api/internal/service/drive"
	embeddingsvc "github.com/InterstormPRO/interstorm/services/api/internal/service/embedding"
	environmentsvc "github.com/InterstormPRO/interstorm/services/api/internal/service/environment"
	exportsvc "github.com/InterstormPRO/interstorm/services/api/internal/service/export"
	feedbacksvc "github.com/InterstormPRO/interstorm/services/api/internal/service/feedback"
	gitsvc "github.com/InterstormPRO/interstorm/services/api/internal/service/git"
	"github.com/InterstormPRO/interstorm/services/api/internal/service/httpsecret"
	imagegensvc "github.com/InterstormPRO/interstorm/services/api/internal/service/imagegen"
	knowledgesvc "github.com/InterstormPRO/interstorm/services/api/internal/service/knowledge"
	llmcatalogsvc "github.com/InterstormPRO/interstorm/services/api/internal/service/llmcatalog"
	mailsvc "github.com/InterstormPRO/interstorm/services/api/internal/service/mail"
	meetingsvc "github.com/InterstormPRO/interstorm/services/api/internal/service/meeting"
	mfasvc "github.com/InterstormPRO/interstorm/services/api/internal/service/mfa"
	notificationsvc "github.com/InterstormPRO/interstorm/services/api/internal/service/notification"
	onecsvc "github.com/InterstormPRO/interstorm/services/api/internal/service/onec"
	pluginsvc "github.com/InterstormPRO/interstorm/services/api/internal/service/plugin"
	previewsvc "github.com/InterstormPRO/interstorm/services/api/internal/service/preview"
	projectsvc "github.com/InterstormPRO/interstorm/services/api/internal/service/project"
	"github.com/InterstormPRO/interstorm/services/api/internal/service/rag"
	rolesvc "github.com/InterstormPRO/interstorm/services/api/internal/service/role"
	serviceaccountsvc "github.com/InterstormPRO/interstorm/services/api/internal/service/serviceaccount"
	settingssvc "github.com/InterstormPRO/interstorm/services/api/internal/service/settings"
	sitesvc "github.com/InterstormPRO/interstorm/services/api/internal/service/site"
	skillpkgsvc "github.com/InterstormPRO/interstorm/services/api/internal/service/skillpkg"
	sprintsvc "github.com/InterstormPRO/interstorm/services/api/internal/service/sprint"
	sqlconnsvc "github.com/InterstormPRO/interstorm/services/api/internal/service/sqlconn"
	ssosvc "github.com/InterstormPRO/interstorm/services/api/internal/service/sso"
	tasksvc "github.com/InterstormPRO/interstorm/services/api/internal/service/task"
	usersvc "github.com/InterstormPRO/interstorm/services/api/internal/service/user"
	websearchsvc "github.com/InterstormPRO/interstorm/services/api/internal/service/websearch"
	"github.com/InterstormPRO/interstorm/services/api/internal/transport/http/handler"
	httpmw "github.com/InterstormPRO/interstorm/services/api/internal/transport/http/middleware"
	"github.com/InterstormPRO/interstorm/services/api/internal/transport/http/router"
	"github.com/InterstormPRO/interstorm/services/api/internal/transport/triggergate"
	"github.com/InterstormPRO/interstorm/services/api/internal/webfetch"
	"github.com/InterstormPRO/interstorm/services/api/internal/websearch"
	"github.com/InterstormPRO/interstorm/services/api/internal/worker"
	"github.com/InterstormPRO/interstorm/services/api/migrations"
)

// agentBotUserID is the fixed UUID of the built-in agent bot user seeded on
// startup: the generic "system actor" for automated changes with no human
// actor (see userdom.SystemActorUserID). It cannot log in.
var agentBotUserID = userdom.SystemActorUserID

// App holds the HTTP server and any resources that need graceful shutdown.
type App struct {
	server                 *http.Server
	publisher              *messaging.Publisher
	activityConsumer       *worker.ActivityConsumer
	notificationConsumer   *worker.NotificationConsumer
	pluginEventConsumer    *worker.PluginEventConsumer
	environmentConsumer    *worker.EnvironmentCommandConsumer
	projectExportConsumer  *worker.ProjectExportConsumer
	automationConsumer     *worker.AutomationConsumer
	taskAutofillConsumer   *worker.TaskAutofillConsumer
	taskAutoAssignConsumer *worker.TaskAutoAssignConsumer
	agentQueueConsumer     *worker.AgentQueueConsumer
	questionConsumer       *worker.QuestionNotificationConsumer
	dueDateScheduler       *worker.DueDateScheduler
	automationRunPurger    *worker.AutomationRunPurger // nil unless AUTOMATION_RUN_RETENTION_DAYS is set
	cronScheduler          *worker.CronScheduler
	changeReconciler       *worker.ChangeReconciler
	docHashBackfill        *worker.DocHashBackfill
	waitScheduler          *worker.WaitScheduler
	// mailSyncWorker runs the mailbox passes and retries the send queue. The feature
	// needs no configuration to exist, so this worker always runs; a deployment with no
	// connected mailbox spends one indexed query per tick.
	mailSyncWorker *worker.MailSyncWorker
	// feedbackWorker drains the feedback_reports queue. Always runs — with the
	// module unconfigured the queue stays empty and the tick is one indexed query.
	feedbackWorker *worker.FeedbackReportWorker
	gitRouter      *gitsvc.Router
	stopGitRouter  context.CancelFunc
	// kbDB is the knowledge-base database, nil when RAG is not configured.
	kbDB *kbdb.DB
	// kbIngestWorker drains pending kb documents; nil when RAG is off.
	kbIngestWorker *worker.KnowledgeIngestWorker
	// kbSyncWorker runs the project mirror, web refresh and reconcile passes;
	// nil when RAG is off.
	kbSyncWorker *worker.KnowledgeSyncWorker
	// Meeting workers are nil when the opt-in feature is disabled.
	meetingProcessingWorker *worker.MeetingProcessingWorker
	meetingRetentionWorker  *worker.MeetingRetentionWorker
	meetingProtocolWorker   *worker.MeetingProtocolWorker
	// siteProvisioningWorker drains sites awaiting provisioning (scaffold,
	// initial commit, push). Always runs — sites only come into existence
	// through CreateSite, so an idle deployment spends one indexed claim per
	// tick and nothing else.
	siteProvisioningWorker *worker.SiteProvisioningWorker
	// siteService is held for one thing: the publish queue is in-process
	// state, so Start reconciles it after a restart (stage 2).
	siteService *sitesvc.Service
	log         *slog.Logger
}

// New builds all dependencies and returns a ready-to-run App.
func New(cfg *config.Config) (*App, error) {
	// The stdout logger plus the in-memory ring buffer that lets an in-app
	// error report carry the server-side slice of its failed request_id.
	log, logBuffer := logger.NewWithBuffer(cfg.Env, logger.DefaultBufferCapacity)
	slog.SetDefault(log)

	// --- Platform -----------------------------------------------------------
	db, err := database.Open(database.Config{
		DSN: cfg.Database.DSN,
	}, log)
	if err != nil {
		return nil, fmt.Errorf("bootstrap: %w", err)
	}

	redisClient, err := cache.NewClient(cfg.Redis.URL, log)
	if err != nil {
		return nil, fmt.Errorf("bootstrap: %w", err)
	}

	cacheStore := cache.NewStore(redisClient, "interstorm:")

	// Per-stream approximate caps chosen for each stream's traffic profile and
	// consumer-group headroom. StreamAgentConversationStatus matches
	// agent-runner's DefaultStatusStreamMaxLen (50,000) so both writers apply
	// the same bound.
	publisher := messaging.NewPublisher(
		redisClient,
		log,
		messaging.WithStreamMaxLen(events.StreamActivities, 100_000),
		messaging.WithStreamMaxLen(events.StreamAgentTriggers, 100_000),
		messaging.WithStreamMaxLen(events.StreamAgentConversationStatus, 50_000),
		messaging.WithStreamMaxLen(events.StreamTaskAssignments, 50_000),
		messaging.WithStreamMaxLen(events.StreamPluginEvents, 50_000),
		messaging.WithStreamMaxLen(events.StreamPluginTriggerEvents, 50_000),
		messaging.WithStreamMaxLen(events.StreamAutomationExternalTriggers, 50_000),
		messaging.WithStreamMaxLen(events.StreamSprintActivities, 50_000),
		messaging.WithStreamMaxLen(events.StreamAgentEnvironmentCommands, 50_000),
	)

	tokenManager := jwttoken.New(cfg.JWT.Secret, cfg.JWT.AccessTTL, cfg.JWT.RefreshTTL)
	// Every authorization decision (route gates, plugin permission checks,
	// effective-permission listings) goes through the IAM authorizer.
	authorizer := pgRepo.NewIAMAuthorizer(db)
	// The "my platform actions" listings, answered by the same engine.
	permissionStore := platformActionsReader{a: authorizer}

	// --- Repositories -------------------------------------------------------
	userRepo := pgRepo.NewUserRepository(db)
	// IAM roles and attachments. The service invalidates the authorizer's
	// cached policies after every committed change, and simulates through the
	// same engine and action registry the gates use.
	roleRepo := pgRepo.NewRoleRepository(db)
	// Role and attachment changes, and accounts losing their access, are
	// announced to services/realtime so open sockets are re-checked at once.
	iamNotifier := events.NotifyIAMChanges(authorizer, publisher)
	roleService := rolesvc.New(roleRepo, iamNotifier, authorizer, authorizer.Registry(), authorizer.Schema()).WithRealtime(publisher)
	projectRepo := pgRepo.NewProjectRepository(db)
	taskRepo := pgRepo.NewTaskRepository(db)
	// The activity log: one repository and one service behind every
	// entity's timeline, the project feed, the agent tab and comments, and
	// the one Recorder every domain service records its changes through.
	activityRecorder := activitysvc.NewRecorder(publisher)
	activityLog := activitysvc.New(pgRepo.NewActivityRepository(db), projectRepo, activityRecorder)
	notificationRepo := pgRepo.NewNotificationRepository(db)
	sprintRepo := pgRepo.NewSprintRepository(db)
	viewRepo := pgRepo.NewViewRepository(db)
	attachmentRepo := pgRepo.NewAttachmentRepository(db)
	docRepo := pgRepo.NewDocumentRepository(db)
	refreshStore := redisRepo.NewRefreshTokenStore(redisClient)
	pluginRepo := pgRepo.NewPluginRepository(db)
	settingsRepo := pgRepo.NewSettingsRepository(db)
	llmCatalogRepo := pgRepo.NewLLMCatalogRepository(db)
	imageProviderRepo := pgRepo.NewImageProviderRepository(db)
	passwordSetTokenRepo := pgRepo.NewPasswordSetTokenRepository(db)
	rawAutomationRepo := pgRepo.NewAutomationRepository(db)
	// Wraps rawAutomationRepo with a cache for graph reads, invalidated on
	// writes — shared between automationService and automationConsumer
	// below so a node/edge edited via the API is visible to the very next
	// automation event. rawAutomationRepo itself is kept around only for
	// StatusUsedByAutomation, a Postgres-specific check outside the
	// automationdom.Repository interface this decorator implements.
	automationRepo := automationsvc.NewCachedRepository(rawAutomationRepo, cacheStore, cfg.Cache.ConfigTTL, log)

	// --- Schema migration ---------------------------------------------------
	// All statements use CREATE TABLE IF NOT EXISTS / INSERT … ON CONFLICT so
	// they are idempotent and safe to re-run on every startup.
	if err := database.RunMigrationsFS(db.DB, migrations.FS); err != nil {
		return nil, fmt.Errorf("bootstrap: auto-migrate: %w", err)
	}
	log.Info("schema migrations applied")

	// --- Role and admin seeding ---------------------------------------------
	// The shipped platform roles must exist (as system roles) before the
	// bootstrap accounts are given SUPER_ADMIN. Every step is idempotent and
	// touches only the shipped roles and the bootstrap accounts.
	roleSeeder := pgRepo.NewRoleSeedRepository(db)
	shippedRoles, err := seedPlatformRoles(context.Background(), roleSeeder, authorizer, log)
	if err != nil {
		return nil, fmt.Errorf("bootstrap: %w", err)
	}
	superAdminRoleID := shippedRoles[defaultroles.SuperAdmin]
	if err := seedAdmin(context.Background(), userRepo, roleSeeder, superAdminRoleID, cfg.Admin, log); err != nil {
		return nil, fmt.Errorf("bootstrap: %w", err)
	}
	if err := seedAgentBotUser(context.Background(), userRepo, roleSeeder, superAdminRoleID, log); err != nil {
		return nil, fmt.Errorf("bootstrap: %w", err)
	}

	// --- Services -----------------------------------------------------------
	authService := authsvc.New(userRepo, tokenManager, refreshStore, cfg.JWT.RefreshTTL, cfg.JWT.RefreshSessionTTL)
	userService := usersvc.New(userRepo, permissionStore).
		WithPasswordSetTokenRepo(passwordSetTokenRepo).
		WithEventPublishing(publisher).
		WithGrantsNotifier(iamNotifier)
	agentRepo := pgRepo.NewAgentRepository(db)
	environmentRepo := pgRepo.NewEnvironmentRepository(db)
	annotationRepo := pgRepo.NewAnnotationRepository(db)
	projectServiceBase := projectsvc.New(projectRepo, taskRepo, agentRepo).
		WithActivityRecorder(activityRecorder).
		WithServiceAccounts(pgRepo.NewServiceAccountRepository(db))
	projectServiceBase = projectServiceBase.WithRoleInvalidator(iamNotifier)
	projectService := projectsvc.NewCachedService(projectServiceBase, cacheStore, cfg.Cache.ProjectTTL, log)
	// Member lists show each member's roles, so changing them drops the cache.
	roleService = roleService.WithMembersCache(projectService)
	taskService := tasksvc.NewCachedService(tasksvc.New(taskRepo).WithAutomationStatusChecker(rawAutomationRepo).WithReferenceLookups(sprintRepo, projectRepo).WithActivityRecorder(activityRecorder), cacheStore, cfg.Cache.ConfigTTL, log)
	sprintService := sprintsvc.NewCachedSprintService(sprintsvc.New(sprintRepo, taskRepo, publisher), cacheStore, cfg.Cache.SprintTTL, log)
	viewService := sprintsvc.NewCachedViewService(sprintsvc.NewViewService(viewRepo, sprintRepo, taskRepo, publisher), cacheStore, cfg.Cache.SprintTTL, log)
	notificationService := notificationsvc.New(notificationRepo, projectRepo, publisher).
		WithEventPublishing(userRepo, cfg.Server.PublicURL).
		WithTitleLookup(taskRepo, docRepo)
	agentService := agentsvc.New(agentRepo, projectService, publisher, pluginRepo)
	// Workspace skill catalog: multi-file skills that agents then attach. The
	// catalog repository is also what AddSkill resolves a package_id through,
	// so attaching copies the package's manifest onto the agent_skills row the
	// runner already reads.
	skillPackageRepo := pgRepo.NewSkillPackageRepository(db)
	skillPackageService := skillpkgsvc.New(skillPackageRepo)
	agentService = agentService.WithSkillPackages(skillPackageRepo)
	// One gateway admin client for the whole instance: the site publisher
	// hot-reloads its server entries through it, and the studio's preview proxy
	// publishes and retires its routes through the very same one — both are
	// edits to the same public server.
	caddyGateway := platformcaddy.New(cfg.Sites.CaddyAdminURL)
	// environmentService calls agent-runner via the same AI_AGENT_URL/
	// AI_AGENT_INTERNAL_KEY pair AgentHandler already uses for its fast
	// calls (see environmentsvc.New's doc comment) — not a new config
	// surface — plus StreamAgentEnvironmentCommands (WithRedisClient) for
	// its 3 calls that wait on a Pod/container becoming ready.
	// agentService.WithEnvironmentService below wires it into
	// CreateAgent/UpdateAgent's default_environment_id validation and
	// StartChatSession/StartGlobalChatSession's environment-attach flow.
	environmentService := environmentsvc.New(environmentRepo, cfg.AIAgentURL, cfg.AIAgentInternalKey).
		WithPublisher(publisher).
		WithRedisClient(redisClient).
		WithPreviewProxy(caddyGateway)
	agentService = agentService.WithEnvironmentService(environmentService)
	agentService = agentService.WithGrantsNotifier(iamNotifier)
	// Every agent run started without an HTTP request of its own (task
	// assignment, automation, comment mention) and the description-write
	// trigger go through this gate — see package triggergate. The agent
	// service itself carries no authorization for them.
	triggerGate := triggergate.New(agentService, authorizer, projectRepo, httpmw.AgentRepoLookups{Repo: agentRepo})
	settingsService := settingssvc.New(settingsRepo)
	llmCatalogService, err := llmcatalogsvc.New(llmCatalogRepo)
	if err != nil {
		return nil, fmt.Errorf("bootstrap: llm catalog: %w", err)
	}
	// encryptor is reused, verbatim, for every at-rest secret in this
	// codebase (agent LLM keys, environment secrets, and — see below —
	// each project's own Jev API key): a nil encryptor (ENCRYPTION_KEY
	// unset) is a valid, non-fatal state that every WithEncryptor-style
	// caller falls back to storing/reading plaintext for.
	var encryptor *secret.Encryptor
	if cfg.Security.EncryptionKey != "" {
		keyBytes, hexErr := secret.DecodeHexKey(cfg.Security.EncryptionKey)
		if hexErr != nil {
			log.Warn("agent LLM key encryption disabled: invalid ENCRYPTION_KEY", "error", hexErr)
		} else if enc, encErr := secret.NewEncryptor(keyBytes); encErr != nil {
			log.Warn("agent LLM key encryption disabled: encryptor init failed", "error", encErr)
		} else {
			encryptor = enc
			agentService = agentService.WithEncryptor(enc)
			// Same Encryptor instance, reused verbatim — an environment's
			// secret_key_encrypted is encrypted at rest exactly like
			// agents.llm_api_key_secret (see migration 000042's own doc
			// comment on that column, and environmentsvc.Service.WithEncryptor).
			environmentService = environmentService.WithEncryptor(enc)
			log.Info("agent LLM API key at-rest encryption enabled")
		}
	} else {
		// Not fatal — deployments using only ACP-type agents and no plugins
		// with stored secrets have nothing to encrypt. But when this is
		// unintentional, the effect is silent: encryptKey() falls back to
		// storing the plaintext unchanged when no encryptor is configured, so
		// LLM API keys, plugin secrets, and per-project Jev API keys end up
		// in the database in plaintext with no error or signal anywhere.
		// Surface it once at startup.
		log.Warn("ENCRYPTION_KEY not set: agent LLM API keys, plugin secrets, and project Jev API keys will be stored in plaintext, not encrypted")
	}
	// Embedding provider for the knowledge base (phase 4, task 4.1). It shares
	// the encryptor above for its at-rest API key; a nil one only forbids
	// storing a key, which the built-in provider does not need. The model
	// catalog is compiled in, so a failure here is a malformed build.
	embeddingService, err := embeddingsvc.New(pgRepo.NewEmbeddingRepository(db), encryptor)
	if err != nil {
		return nil, fmt.Errorf("embedding service: %w", err)
	}

	// SQL data connectors (phase 5, task 5.1). They share the encryptor above
	// for their at-rest passwords; a nil one stores them in plaintext, the
	// same fallback every WithEncryptor-style secret in this codebase has. The
	// connections live in the main database (migration 000102), so they exist
	// whether or not kb-db is configured.
	sqlConnectionHandler := handler.NewSQLConnectionHandler(
		sqlconnsvc.New(pgRepo.NewSQLConnectionRepository(db), encryptor),
	)

	// 1C data connectors (phase 5, task 5.4). Same story: the encryptor seals
	// their passwords at rest, and the connections live in the main database
	// (migration 000104). Their OData client only issues GET requests.
	onecConnectionHandler := handler.NewOnecConnectionHandler(
		onecsvc.New(pgRepo.NewOnecConnectionRepository(db), encryptor),
	)

	// --- Knowledge base (kb-db) ---------------------------------------------
	// Optional: without both DSNs the whole RAG feature is off and every other
	// feature behaves exactly as before. With them, the schema is migrated as
	// kb_app, the width the vectors were created with is checked against the
	// embedding provider (pgvector needs a fixed one), and kb_reader is proven
	// read-only before the server accepts a request.
	var (
		kbDB             *kbdb.DB
		knowledgeRepo    *pgRepo.KnowledgeRepository
		knowledgeService *knowledgesvc.Service
		ragHandler       *handler.RAGHandler
	)
	if cfg.KB.AppDSN != "" {
		kbDB, err = kbdb.Open(context.Background(), kbdb.Config{AppDSN: cfg.KB.AppDSN, ReaderDSN: cfg.KB.ReaderDSN}, log)
		if err != nil {
			return nil, fmt.Errorf("bootstrap: %w", err)
		}
		embeddingSettings, getErr := embeddingService.Get(context.Background())
		if getErr != nil {
			_ = kbDB.Close()
			return nil, fmt.Errorf("bootstrap: knowledge base: read embedding settings: %w", getErr)
		}
		if err := kbDB.Migrate(context.Background(), embeddingSettings.Dimension); err != nil {
			_ = kbDB.Close()
			return nil, fmt.Errorf("bootstrap: %w", err)
		}
		if err := kbDB.VerifyReader(context.Background()); err != nil {
			_ = kbDB.Close()
			return nil, fmt.Errorf("bootstrap: %w", err)
		}
		knowledgeRepo = pgRepo.NewKnowledgeRepository(kbDB.App)
		knowledgeService = knowledgesvc.New(knowledgeRepo)
		agentService = agentService.WithKnowledgeBindings(knowledgeService, log)
		// Search takes the kb_reader pool and nothing else: rag_search can read
		// vectors, can never write one, and refuses at boot if the role turns
		// out to be writable (kbdb.VerifyReader above).
		ragHandler = handler.NewRAGHandler(rag.New(pgRepo.NewKnowledgeReader(kbDB.Reader), embeddingService, log))
		log.Info("knowledge base ready", "embedding_dimension", embeddingSettings.Dimension)
	} else {
		log.Info("knowledge base disabled: KB_APP_DSN and KB_READER_DSN are not set")
	}
	// IP allow-lists and TOTP second factor, checked after the password. With
	// no enrollments, CIDRs or policy configured (the default) it is a no-op.
	// TOTP enrollment needs the encryptor; without it only the allow-lists work.
	mfaService := mfasvc.New(pgRepo.NewMFARepository(db), encryptor, "Interstorm PRO")
	// Passkeys need a relying-party identity, taken from PUBLIC_URL; without
	// one they stay off and accounts keep using TOTP.
	// The store is installed either way, so accounts that already registered a
	// passkey keep owing a second factor if the relying party goes missing.
	passkeyRepo := pgRepo.NewPasskeyRepository(db)
	mfaService.WithPasskeyStore(passkeyRepo)
	if rp, ok := mfasvc.RelyingPartyFromURL(cfg.Server.PublicURL, cfg.Server.PasskeyRPID, "Interstorm PRO"); ok {
		if _, err := mfaService.WithPasskeys(passkeyRepo, redisRepo.NewCeremonyStore(redisClient), rp); err != nil {
			log.Warn("passkeys disabled: invalid relying-party config; accounts with a passkey cannot sign in until it is fixed", "error", err)
		}
	} else {
		log.Warn("PUBLIC_URL not set or invalid: passkeys are disabled; accounts with a passkey cannot sign in until it is set (or an admin resets their MFA)")
	}
	authService.WithLoginGate(mfaService)
	// Wrong-password lockout per username: 10 failures within 15 minutes lock
	// that name for 15 minutes. Held in Redis, so it covers every API instance.
	loginThrottle := redisRepo.NewLoginThrottle(redisClient, 10, 15*time.Minute, 15*time.Minute)
	authService.WithLoginThrottle(loginThrottle)
	// Reassigned (unlike agentService/environmentService above) because
	// projectServiceBase is a local var read again below when wiring
	// ProjectHandler's Jev-config option — WithEncryptor mutates in place,
	// so this is belt-and-suspenders, not load-bearing, but keeps the
	// pointer's provenance obvious at every read site.
	projectServiceBase = projectServiceBase.WithEncryptor(encryptor)
	ssoService := ssosvc.New(pgRepo.NewSSORepository(db), redisRepo.NewSSOStateStore(redisClient, 10*time.Minute),
		userRepo, userService, authService, log).WithEncryptor(encryptor).WithIPCheck(mfaService).
		WithPasswordPolicy(mfaService)
	// SSO-only mode: turning it on needs an enabled provider, and password
	// set/reset/change is refused to the accounts it keeps off passwords.
	mfaService.WithSSOProviders(ssoService)
	userService.WithPasswordPolicy(mfaService)
	activityService := tasksvc.NewActivityService(activityLog, taskRepo, projectRepo).
		WithNotificationService(notificationService).
		WithAgentTrigger(triggerGate)
	notificationConsumer := worker.NewNotificationConsumer(redisClient, notificationService, log, projectRepo, triggerGate).
		WithActivityRecorder(activityService)
	activityConsumer := worker.NewActivityConsumer(redisClient, pgRepo.NewActivityRepository(db), projectRepo, log)
	environmentConsumer := worker.NewEnvironmentCommandConsumer(redisClient, environmentService, log)
	docService := docsvc.New(docRepo, projectRepo).WithRealtime(publisher)
	docActivityService := docsvc.NewActivityService(activityLog, docRepo).WithAgentTrigger(triggerGate, projectRepo).WithNotificationService(notificationService)
	// A block may write tasks in another project only through the super admin's
	// allow-list (migration 000155), and the block has no second barrier: the walk
	// runs with the system's authority rather than a member's IAM rights. Both
	// enforcement points get the same cached service — save time refuses a config
	// the list does not name, run time asks again in case the grant was revoked
	// after the graph went live.
	automationService := automationsvc.New(automationRepo, taskRepo, projectRepo, publisher).WithCrossProjectGate(projectService)
	automationConsumer := worker.NewAutomationConsumer(redisClient, automationRepo, taskRepo, taskService, activityService, publisher, log).WithNotifier(notificationService).WithUserSetRecorder(taskRepo).WithCrossProjectGate(projectService)
	taskAutofillConsumer := worker.NewTaskAutofillConsumer(redisClient, taskService, taskRepo, projectService, activityService, encryptor, log)
	taskAutoAssignConsumer := worker.NewTaskAutoAssignConsumer(redisClient, taskService, projectRepo, projectService, activityService, encryptor, log)
	dueDateScheduler := worker.NewDueDateScheduler(redisClient, automationConsumer, log)
	// Run history is kept forever unless the operator sets a retention.
	var automationRunPurger *worker.AutomationRunPurger
	if days := cfg.Automation.RunRetentionDays; days > 0 {
		automationRunPurger = worker.NewAutomationRunPurger(redisClient, rawAutomationRepo, time.Duration(days)*24*time.Hour, log)
	}
	cronScheduler := worker.NewCronScheduler(redisClient, automationConsumer, log)
	waitScheduler := worker.NewWaitScheduler(redisClient, automationConsumer, log)
	changeReconciler := newChangeReconciler(db, publisher, taskRepo, sprintRepo, log)
	// Fills the content hash on documents written before the column existed.
	docHashBackfill := worker.NewDocHashBackfill(docRepo, log)

	// Object storage — defaults to RustFS; switches to AWS S3 when STORAGE_PROVIDER=s3.
	storageClient, err := newStorageClient(context.Background(), cfg)
	if err != nil {
		return nil, fmt.Errorf("bootstrap: storage client: %w", err)
	}
	if cfg.Storage.Provider != "s3" {
		if err := storageClient.EnsureBucket(context.Background(), cfg.Storage.Bucket); err != nil {
			return nil, fmt.Errorf("bootstrap: ensure storage bucket: %w", err)
		}
	}

	attachmentService := attachmentsvc.New(attachmentRepo, attachmentsvc.NewTaskOwnerChecker(taskRepo), attachmentsvc.NewDocOwnerChecker(docRepo), storageClient, cfg.Storage.Bucket)

	// The superadmin block registry: a missing row means enabled, so a fresh
	// installation keeps every built-in block and only opt-outs are stored.
	blockSettingsService := automationsvc.NewBlockSettings(pgRepo.NewAutomationBlockSettingsRepository(db))
	automationService.WithBlockSettings(blockSettingsService)

	// Document automation (parse a scan, fill a Word/Excel/JSON template).
	// Every provider is optional: without one the blocks fail with
	// "provider not configured" while forms can still be authored.
	var docautoExtractor docautosvc.Extractor
	if cfg.Docauto.LLMBaseURL != "" && cfg.Docauto.LLMModel != "" {
		docautoExtractor = docautosvc.NewLLMExtractor(docautosvc.NewLLMCompleter(llm.New(llm.Config{
			BaseURL: cfg.Docauto.LLMBaseURL,
			APIKey:  cfg.Docauto.LLMAPIKey,
			Model:   cfg.Docauto.LLMModel,
			Timeout: cfg.Docauto.LLMTimeout,
		})))
	}
	// The same provider, now resolvable per run: the stored row decides between
	// these environment values, the meetings protocol provider, or an endpoint of
	// the block's own. Until the settings tab is touched the row says "env", so
	// an existing installation keeps the behaviour above unchanged.
	docautoProviders := docautosvc.NewProviders(pgRepo.NewDocautoProviderRepository(db), encryptor, cfg.Docauto)
	// The document worker is the cheap first tier: it levels the scan and reads
	// it locally, and the paid engines are only asked about what it could not
	// read. One client serves both roles it implements — the OCR chain and the
	// text layer the markup editor aligns its blocks against — because they are
	// the same service over one contract.
	docWorker := docworker.New(docworker.Config{
		BaseURL: cfg.Docauto.WorkerURL,
		Token:   cfg.Docauto.WorkerToken,
		Timeout: cfg.Docauto.WorkerTimeout,
	})
	docautoVision := platformdocauto.NewVisionClient(platformdocauto.VisionConfig{
		BaseURL: cfg.Docauto.LLMBaseURL,
		APIKey:  cfg.Docauto.LLMAPIKey,
		Model:   cfg.Docauto.VisionModel,
		Timeout: cfg.Docauto.VisionTimeout,
	})
	// One extractor serves both the chat upload path and the docauto parse block,
	// so "which files carry their own text" is decided in a single place: a Word
	// contract or a CSV reads the same way here as it does in a dialog, instead of
	// the pipeline growing a second table of extensions to drift against it.
	uploadExtractor := attachmentsvc.NewExtractor(docWorker, docautoVision)
	docautoService := docautosvc.New(docautosvc.Options{
		Repo:      pgRepo.NewDocautoRepository(db),
		Files:     attachmentService,
		Worker:    docWorker,
		WorkerPDF: docWorker,
		OCR: platformdocauto.NewYandexRecognizer(platformdocauto.YandexConfig{
			Endpoint: cfg.Docauto.OCREndpoint,
			APIKey:   cfg.Docauto.OCRAPIKey,
			FolderID: cfg.Docauto.OCRFolderID,
			Model:    cfg.Docauto.OCRModel,
			Timeout:  cfg.Docauto.OCRTimeout,
		}),
		Vision:    docautoVision,
		Extractor: docautoExtractor,
		Providers: docautoProviders,
		// The same resolver answers for the reading tiers: the clients above stay as
		// the environment's chain, and a run rebuilds its own from the row so a
		// setting saved on the page applies to the next automation, not the next
		// restart. The chat attachment extractor keeps the clients above — its tiers
		// are the deployment's, not the panel's.
		Recognition: docautoProviders,
		Digital:     uploadExtractor,
	})
	automationConsumer.WithDocauto(docautoService)

	// A file a person brings into a dialog from their own disk (migration
	// 000119). The workspace policy decides what is refused; the text underneath
	// it is the extractor built above, over the two clients document automation
	// already created, because they already know how to read a PDF text layer and
	// describe an image. Both are optional by construction: an unconfigured
	// instance still stores the file and marks the extraction skipped rather than
	// failing the upload.
	attachmentService.
		WithUploadPolicy(settingsService).
		WithExtractor(uploadExtractor)
	// A message can name the files it carries, and the agent service is the one
	// that knows the conversation id on every send path — including a chat
	// session, which the composer reaches without a conversation in hand. It
	// checks the names against the same limits the upload route enforced, so a
	// turn can't quote an attachment from another dialog or blow past the cap.
	agentService = agentService.WithTurnAttachments(attachmentService)
	// The same service stores the bytes an agent memory keeps (migration
	// 000141): the object store, the files registry, the workspace policy and the
	// extractor above are all it needs, and the agent service only owns the link
	// row. Wiring it here rather than leaving it nil is what lets a person attach
	// a template to a memory from the settings page and an agent store one through
	// its own MCP tool.
	agentService = agentService.WithMemoryFileService(attachmentService)

	// Cloud-drive connector (drive feature, slice A). The client speaks one
	// provider (Yandex Disk), reads public links and pasted tokens with no
	// OAuth application at all, and adds the consent flow when the
	// application's id, secret and redirect URL are configured. Secrets are
	// sealed with the same encryptor as the SQL and 1C connectors.
	driveClient := platformdrive.New(platformdrive.Config{
		APIBaseURL:        cfg.Drive.APIBaseURL,
		OAuthAuthorizeURL: cfg.Drive.OAuthAuthorizeURL,
		OAuthTokenURL:     cfg.Drive.OAuthTokenURL,
		ClientID:          cfg.Drive.OAuthClientID,
		ClientSecret:      cfg.Drive.OAuthClientSecret,
		RedirectURL:       cfg.Drive.OAuthRedirectURL,
	})
	driveService := drivesvc.New(pgRepo.NewDriveRepository(db), encryptor, driveClient).
		WithOAuth(driveClient).
		WithAttacher(attachmentService).
		WithLogger(log)
	driveHandler := handler.NewDriveHandler(driveService)
	automationConsumer.WithDrive(driveService)

	// Mail service desk (mail feature, slice 1). One row per connected team address,
	// its credential sealed by the same encryptor as the drive and SQL connectors. The
	// provider's OAuth application is a row in mail_oauth_applications that an admin
	// edits on the settings screen rather than an environment line — which is what lets
	// a self-hosted installation register its own application in Entra, Yandex or VK
	// without a redeploy. The one configuration entry is the deployment's own network:
	// a self-hosted Exchange or Postfix lives on a private address, and only the
	// operator can say which hostnames mean that.
	mailPrivateHosts, rejectedMailHosts := netguard.NewPrivateHosts(cfg.Mail.PrivateHosts)
	for _, entry := range rejectedMailHosts {
		log.Warn("MAIL_PRIVATE_HOSTS: ignoring entry, only exact ASCII hostnames are accepted (punycode for international names, no leading or trailing dot)", "entry", entry)
	}
	if !mailPrivateHosts.Empty() {
		log.Warn("a connected mailbox may be pointed at a private network address for these hosts", "hosts", mailPrivateHosts.Names())
	}
	mailRepository := pgRepo.NewMailRepository(db)
	mailService := mailsvc.New(mailRepository, encryptor).
		WithPublisher(publisher).
		WithPrivateHosts(mailPrivateHosts).
		// The thread screen's "create a task" writes to the same board the rest of the
		// product does, through the same cached service the annotation's create-task
		// uses; the public URL is what the link written into the task's description
		// points at.
		WithTaskCreator(taskService).
		WithPublicURL(cfg.Server.PublicURL).
		WithLogger(log)
	mailSyncWorker := worker.NewMailSyncWorker(mailRepository, mailService, redisClient, log)
	// The member repository is for one route only: creating a task from a request takes
	// the caller's project_members id, because that is what tasks.reporter_id points at
	// — the same reason the annotation handler is given the repository.
	mailHandler := handler.NewMailHandler(mailService).WithMemberRepo(projectRepo)
	// The two mail blocks of an automation graph run through the same service the screen
	// does, so a graph's letter is subject to the same rules about who may send, which
	// request it belongs to and what a repeated idempotency key means. Without this line
	// the blocks fail their run step with "mail access is not configured" rather than
	// panicking — the shape every other optional dependency takes.
	automationConsumer.WithMail(mailService)

	// In-app error reports. The same SMTP transport the mail service desk
	// dials through, but a workspace-wide singleton row an admin fills in the
	// settings tab rather than a per-project mailbox: a report is stored
	// first and mailed by the worker below, so a slow server never loses an
	// error someone took the time to send. The client's X-Request-ID is
	// resolved against the log ring buffer at intake time.
	feedbackRepo := pgRepo.NewFeedbackRepository(db)
	feedbackService := feedbacksvc.New(feedbackRepo, feedbackRepo, encryptor, mailPrivateHosts, logBuffer, userRepo)
	feedbackWorker := worker.NewFeedbackReportWorker(feedbackRepo, feedbackService, log)
	feedbackHandler := handler.NewFeedbackHandler(feedbackService)

	// Outbound HTTP credentials and the ledger that guards the two blocks that
	// use them. A call_api or docauto_send_document node now stores a
	// "secret:<uuid>" reference in its config instead of a token, so the token
	// never reaches anyone with workflows:read; the value lives here, sealed with
	// the same key as every other connector credential. The ledger is the same
	// blocks' repeat guard and their journal: see migrations 000121 and 000122.
	httpSecretRepo := pgRepo.NewHttpSecretRepository(db)
	httpSecretService := httpsecretsvc.New(httpSecretRepo, encryptor)
	httpSecretHandler := handler.NewHttpSecretHandler(httpSecretService)
	automationConsumer.WithHTTPSecrets(httpSecretService)
	apiCallLedger := pgRepo.NewAutomationAPICallRepository(db)
	apiCallHandler := handler.NewAPICallHandler(apiCallLedger)
	automationConsumer.WithAPICallLedger(apiCallLedger)
	automationService.WithHTTPSecrets(httpSecretService)
	// The journal's own retention (30 days of rows, 24 hours for a stored answer)
	// is enforced by the same leader-locked sweep that cleans run history.
	cronScheduler.WithAPICallPurge(apiCallLedger)

	// Office documents (docx/xlsx/pptx) have no rendering of their own in a
	// browser; the attachment preview endpoints convert them to PDF with the
	// LibreOffice binary baked into this image and cache the result in the
	// attachments bucket, keyed by file id.
	officeConverter := officeconvert.New(officeconvert.Config{
		Binary:      cfg.OfficePreview.Binary,
		Timeout:     cfg.OfficePreview.Timeout,
		MaxBytes:    cfg.OfficePreview.MaxBytes,
		Concurrency: cfg.OfficePreview.Concurrency,
	})
	previewService := previewsvc.New(storageClient, cfg.Storage.Bucket, officeConverter, log)
	// The markup editor's canvas is the same rendering: attaching it here keeps
	// one conversion path (and one cache) for every Office document the API
	// hands to a browser.
	docautoService.WithPreviews(previewService)

	// Meetings remain mounted when disabled so the client can read the
	// capability endpoint and hide the feature without a build-time flag.
	meetingRepo := pgRepo.NewMeetingRepository(db)
	var meetingLiveKit meetingsvc.LiveKit
	var meetingWebhooks handler.MeetingWebhookReceiver
	if cfg.Meetings.Enabled {
		client := livekitadapter.New(livekitadapter.Config{
			URL: cfg.Meetings.LiveKitURL, PublicURL: cfg.Meetings.LiveKitPublicURL,
			APIKey: cfg.Meetings.LiveKitAPIKey, APISecret: cfg.Meetings.LiveKitAPISecret,
			TokenTTL: cfg.Meetings.TokenTTL, S3Endpoint: cfg.Storage.Endpoint,
			S3Region: cfg.Storage.Region, S3Bucket: cfg.Storage.Bucket,
			S3AccessKey: cfg.Storage.AccessKeyID, S3SecretKey: cfg.Storage.SecretAccessKey,
			S3UseSSL: cfg.Storage.UseSSL,
		})
		meetingLiveKit, meetingWebhooks = client, client
	}
	// The STT and protocol providers are administrator-managed rows with the
	// MEETING_STT_* / MEETING_LLM_* environment as the fallback; the resolver
	// also owns the two connection probes behind the settings page.
	meetingProviders := meetingsvc.NewProviders(meetingRepo, encryptor, cfg.Meetings)
	// The document blocks may be pointed at the meetings protocol provider, which
	// exists only from here on — hence the late wiring, same as the preview
	// service's.
	docautoProviders.WithMeetings(meetingProviders)
	meetingService := meetingsvc.New(meetingRepo, meetingLiveKit, attachmentService, taskRepo, projectRepo,
		notificationService, activityService, publisher, meetingsvc.Config{Meetings: cfg.Meetings}).
		WithProviders(meetingProviders)
	meetingHandler := handler.NewMeetingHandler(meetingService,
		handler.WithMeetingAuthorizer(authorizer),
		handler.WithMeetingWebhookReceiver(meetingWebhooks),
	)
	meetingProviderHandler := handler.NewMeetingProviderHandler(meetingService)

	// The image generation provider is a workspace-wide row every agent uses
	// through the generate_image tool; IMAGE_PROVIDER_* stays as the fallback.
	imageProviderService := imagegensvc.New(imageProviderRepo, encryptor, cfg.ImageGen)
	imageProviderHandler := handler.NewImageProviderHandler(imageProviderService)
	var meetingProcessingWorker *worker.MeetingProcessingWorker
	var meetingRetentionWorker *worker.MeetingRetentionWorker
	var meetingProtocolWorker *worker.MeetingProtocolWorker
	if cfg.Meetings.Enabled {
		ffmpegPath, err := exec.LookPath("ffmpeg")
		if err != nil {
			return nil, fmt.Errorf("bootstrap: meetings require ffmpeg: %w", err)
		}
		processor := meetingsvc.NewProcessor(attachmentService, meetingService, meetingProviders, cfg.Meetings.STTMaxUploadBytes, ffmpegPath)
		meetingProcessingWorker = worker.NewMeetingProcessingWorker(meetingRepo, processor, meetingService, log)
		meetingRetentionWorker = worker.NewMeetingRetentionWorker(meetingRepo, attachmentService, cfg.Meetings.AudioRetention, log)
		meetingProtocolWorker = worker.NewMeetingProtocolWorker(meetingRepo, meetingService, log)
	}

	// Ingestion (phase 4, task 4.3): uploads land in the shared object store,
	// and this worker is the only writer that turns them into chunks. It exists
	// only when kb-db is configured; without it documents could be queued but
	// never processed.
	//
	// The same pipeline instance also serves the management API's upload
	// endpoint (task 4.5), so a browser upload and a queued row share one set
	// of rules — size, format, sha256 dedupe — instead of two.
	var (
		kbIngestWorker   *worker.KnowledgeIngestWorker
		kbSyncWorker     *worker.KnowledgeSyncWorker
		knowledgeHandler *handler.KnowledgeHandler
	)
	if kbDB != nil && knowledgeRepo != nil {
		kbPipeline := ingest.NewPipeline(knowledgeRepo, embeddingService, storageClient, cfg.Storage.Bucket, log)
		kbIngestWorker = worker.NewKnowledgeIngestWorker(knowledgeRepo, kbPipeline, log)
		// Task 4.6: the mirror passes read the main database and the web
		// through their own adapters, and hand the resulting text to the same
		// pipeline an upload goes through.
		knowledgeService = knowledgeService.
			WithIngestion(kbPipeline, storageClient, cfg.Storage.Bucket).
			WithSync(pgRepo.NewKnowledgeSyncSource(db), webfetch.New(),
				knowledgesvc.SyncOptions{RefreshInterval: cfg.KB.WebRefreshInterval})
		kbSyncWorker = worker.NewKnowledgeSyncWorker(redisClient, knowledgeService, log).
			WithMirrorInterval(cfg.KB.SyncInterval)
		knowledgeHandler = handler.NewKnowledgeHandler(knowledgeService)
	}

	// --- Agents' web tools (web_search / web_fetch / save_page_to_knowledge) ---
	//
	// Every outbound read is made by this process, so the engine, the budgets and
	// the address guard apply to all three planes an agent runs in — the chat loop
	// without a sandbox, a Goose container, a provider CLI — instead of being a
	// suggestion each of them could route around.
	//
	// The settings row wins over the environment and the environment over
	// DuckDuckGo, so a stand that has never opened the admin tab keeps the
	// behaviour its .env describes. A SearXNG inside the perimeter is reachable
	// only through WEB_SEARCH_ALLOWED_HOSTS, an operator's list read here and never
	// extended by an agent's or a project's settings; an allowlisted name still
	// cannot reach loopback, link-local, CGNAT or a metadata address.
	var (
		webSearchHandler         *handler.WebSearchHandler
		webSearchSettingsHandler *handler.WebSearchSettingsHandler
	)
	if cfg.WebSearch.Disabled {
		log.Info("agents' web tools disabled by configuration")
	} else if engine, engineErr := websearch.NewEngine(websearch.Options{
		PrivateHosts: cfg.WebSearch.AllowedHosts,
		ProxyURL:     cfg.WebSearch.ProxyURL,
		UserAgent:    cfg.WebSearch.UserAgent,
	}); engineErr != nil {
		// A bad WEB_SEARCH_ALLOWED_HOSTS entry is an operator's mistake in a
		// deployment setting. Refusing to boot would take the whole product down
		// for a feature no human uses, so the tools stay off and say why.
		log.Error("agents' web tools disabled: could not build the search client", "error", engineErr)
	} else {
		var store websearchdom.Store = websearchsvc.NewMemoryStore()
		if redisClient != nil {
			// Two API replicas must share one budget; an in-process counter would
			// silently double it.
			store = websearchsvc.NewRedisStore(redisClient)
		}
		webSearchService := websearchsvc.New(engine, pgRepo.NewWebSearchRepository(db), cfg.WebSearch, log).
			WithSecrets(encryptor).
			// The same guarded page reader the knowledge base's web sources use, so
			// a fetched page and a saved one are read by one code under one rule.
			WithPages(webfetch.New()).
			WithAgentGate(pgRepo.NewAgentWebGate(db)).
			WithStore(store)
		if knowledgeService != nil {
			// save_page_to_knowledge is the knowledge base's own link ingest, and
			// only into a base this agent is bound to — the same binding rag_search
			// reads. Without kb-db the tool answers "not configured" rather than
			// pretending the page was stored.
			webSearchService = webSearchService.WithKnowledge(knowledgeService, pgRepo.NewKnowledgeReader(kbDB.Reader))
		}
		webSearchHandler = handler.NewWebSearchHandler(webSearchService)
		webSearchSettingsHandler = handler.NewWebSearchSettingsHandler(webSearchService)
	}
	// projectExportService builds asynchronous project exports (a zip of tasks,
	// task comments/activities and docs):
	// the handler only queues them on a Valkey stream, projectExportConsumer
	// runs them and uploads the file to the same object store attachments use.
	projectExportService := exportsvc.New(pgRepo.NewProjectExportRepository(db), projectRepo, projectRepo, taskRepo, sprintRepo, docRepo, pgRepo.NewActivityRepository(db), storageClient, cfg.Storage.Bucket, publisher, log).WithPublicURL(cfg.Server.PublicURL)
	projectExportConsumer := worker.NewProjectExportConsumer(redisClient, projectExportService, log)
	// annotationService backs the Interstorm PRO browser extension's on-page comments
	// (apps/extension) — attachmentRepo satisfies TaskAttachmentLinker
	// directly (its own CreateTaskAttachment), and taskService/
	// environmentService/storageClient are the same instances already
	// wired above, not new ones.
	annotationService := annotationsvc.New(annotationRepo, environmentService, taskService, attachmentRepo, attachmentRepo, storageClient, cfg.Storage.Bucket).
		WithPublicURL(cfg.Server.PublicURL).
		WithActivityRecorder(activityService).
		WithActivityLog(activityRecorder)
	userService = userService.WithAvatarService(attachmentService)
	agentService = agentService.WithAvatarService(attachmentService)
	// Unlike userService/agentService above, this return value isn't
	// reassigned: projectService (the cached wrapper built from
	// projectServiceBase back at its construction) already holds this same
	// *Service pointer, and WithAvatarService mutates it in place, so the
	// config takes effect through projectService too. Reassigning here would
	// itself go unused (and trip staticcheck's SA4006) since projectServiceBase
	// is never read again after this line.
	projectServiceBase.WithAvatarService(attachmentService)
	settingsService.WithAvatarService(attachmentService)

	// --- API Key management -------------------------------------------------
	apiKeyRepo := pgRepo.NewAPIKeyRepository(db)
	apiKeyService := apikeysvc.New(apiKeyRepo)
	serviceAccountService := serviceaccountsvc.New(pgRepo.NewServiceAccountRepository(db)).WithGrantsNotifier(iamNotifier)
	serviceAccountService.WithAvatarService(attachmentService)
	// An agent authenticates with its own API key (an api_keys row of its
	// account) and acts with its own permissions only; there is no shared
	// agent key and no way to act on behalf of a user.

	// --- Plugin infrastructure ----------------------------------------------
	// sqlx.DB embeds *sql.DB; plugin infrastructure uses the raw driver interface.
	sqlDB := db.DB

	pluginStore, err := pluginrt.NewStore(context.Background(), pluginrt.StoreConfig{
		Store:       cfg.Plugins.Store,
		WASMDir:     cfg.Plugins.WASMDir,
		FrontendDir: cfg.Plugins.FrontendDir,
		MCPDir:      cfg.Plugins.MCPDir,
		SkillsDir:   cfg.Plugins.SkillsDir,
		S3Bucket:    cfg.Storage.Bucket,
		S3Prefix:    cfg.Plugins.S3Prefix,
		S3Region:    cfg.Storage.Region,
		// Reuse the attachment storage client so PLUGINS_STORE=s3 honours the
		// same endpoint and credentials (RustFS or AWS) as the rest of the app.
		S3Client: storageClient.Raw(),
	})
	if err != nil {
		return nil, fmt.Errorf("bootstrap: plugin store: %w", err)
	}

	pluginMigrationRunner := pluginrt.NewMigrationRunner(sqlDB, pluginStore, log)

	// settingsReader resolves live branding for the interstorm.settings_get host
	// function so plugin-rendered content reflects an admin's logo/color
	// changes immediately, rather than a value baked in earlier — see
	// pluginrt.SettingsReader's doc comment.
	settingsReader := pluginrt.SettingsReaderFunc(func(ctx context.Context) (pluginrt.BrandingSnapshot, error) {
		ws, err := settingsService.Get(ctx)
		if err != nil {
			return pluginrt.BrandingSnapshot{}, err
		}
		var snap pluginrt.BrandingSnapshot
		if ws.BrandName != nil {
			snap.BrandName = *ws.BrandName
		}
		if ws.PrimaryColorLight != nil {
			snap.PrimaryColorLight = *ws.PrimaryColorLight
		}
		if ws.PrimaryColorDark != nil {
			snap.PrimaryColorDark = *ws.PrimaryColorDark
		}
		if logoURL, _ := attachmentService.ResolveAvatarURL(ctx, ws.LogoKey); logoURL != nil {
			snap.LogoURL = *logoURL
		}
		return snap, nil
	})

	// passwordSetTokenIssuer backs the interstorm.password_set_token_issue host
	// function with userService's existing token issuance — a plugin calls
	// this on demand, per user_id, rather than the raw token ever being
	// embedded in the user.created event payload every subscriber receives.
	passwordSetTokenIssuer := pluginrt.PasswordSetTokenIssuerFunc(userService.IssuePasswordSetToken)

	fetchPrivateHosts, rejectedHosts := netguard.NewPrivateHosts(cfg.Plugins.FetchPrivateHosts)
	for _, entry := range rejectedHosts {
		log.Warn("PLUGIN_FETCH_PRIVATE_HOSTS: ignoring entry, only exact ASCII hostnames are accepted (punycode for international names, no leading or trailing dot)", "entry", entry)
	}
	if !fetchPrivateHosts.Empty() {
		log.Warn("interstorm.fetch may reach private network addresses for these hosts", "hosts", fetchPrivateHosts.Names())
	}

	pluginRuntime := pluginrt.NewRuntime(pluginStore, pluginrt.HostServices{
		DB:        sqlDB,
		Log:       log,
		Publisher: publisher,
		// netguard.NewSafeHTTPClient pins the dial to the exact IP validated
		// by isAllowedFetchDomain (runtime.go), closing a DNS-rebinding gap:
		// a plain client re-resolves DNS independently at dial time, so an
		// answer that differs from (or changes after) the check bypasses it
		// entirely — the same vulnerability class as GHSA-cj3q-c44j-q8p9,
		// just a different call site. marketplace.go and installer.go
		// already use netguard for their own clients; this one (interstorm.fetch,
		// used by every installed plugin's outbound calls) was the one
		// netguard's own package doc says it was built for but never got
		// wired up. PLUGIN_FETCH_PRIVATE_HOSTS relaxes the IP rule for the
		// listed hosts only, for this client only; the pin stays.
		HTTPClient:             netguard.NewSafeHTTPClientWithPrivateHosts(30*time.Second, fetchPrivateHosts),
		FetchPrivateHosts:      fetchPrivateHosts,
		Authorizer:             authorizer,
		Cache:                  cacheStore,
		SettingsReader:         settingsReader,
		PasswordSetTokenIssuer: passwordSetTokenIssuer,
		Config: map[string]string{
			"ENCRYPTION_KEY": cfg.Security.EncryptionKey,
			"PUBLIC_URL":     cfg.Server.PublicURL,
		},
	}, pluginrt.ResourceLimits{
		MaxCallDuration:     cfg.Plugins.Limits.MaxCallDuration,
		MaxMemoryPages:      cfg.Plugins.Limits.MaxMemoryPages,
		MaxRequestBodyBytes: cfg.Plugins.Limits.MaxRequestBodyBytes,
	}, log)
	marketplaceClient := pluginrt.NewMarketplaceClient(cfg.Plugins.MarketplaceCatalogURL, cfg.Plugins.MarketplaceTimeout)
	installerHTTPClient := &http.Client{Timeout: cfg.Plugins.MarketplaceTimeout}
	pluginInstaller := pluginrt.NewInstaller(pluginStore, installerHTTPClient, log)

	pluginService := pluginsvc.New(pluginRepo).WithHostVersion(cfg.Release.Version).WithActionRegistry(authorizer.Registry())

	// Make the actions installed plugins declare known to role validation
	// (a clash between two plugins is logged; the rest are still registered).
	if err := pluginService.SyncActions(context.Background()); err != nil {
		log.Error("plugin: registering declared actions", "error", err)
	}

	// Load all enabled plugins from the DB into the WASM runtime.
	installedPlugins, err := pluginService.ListPlugins(context.Background())
	if err != nil {
		return nil, fmt.Errorf("bootstrap: plugin: list: %w", err)
	}
	// Run per-plugin DB migrations before loading WASM modules.
	for _, p := range installedPlugins {
		if !p.Enabled {
			continue
		}
		if err := pluginMigrationRunner.Run(context.Background(), p.Name); err != nil {
			log.Error("plugin: migration failed", "name", p.Name, "error", err)
		}
	}
	if err := pluginRuntime.LoadAll(context.Background(), installedPlugins); err != nil {
		log.Error("plugin: some plugins failed to load", "error", err)
	}

	// Wire the plugin runtime into the automation engine so
	// plugin-contributed trigger/condition/action node types validate and
	// execute: automationService.WithPluginNodeResolver gates node
	// creation/update (rejecting unrecognized types), automationConsumer.
	// WithPluginRuntime dispatches plugin condition/action nodes mid-walk via
	// the same EvaluateCondition/RunAction WASM bridge HandleRequest uses.
	automationConsumer.WithJevProjectService(projectService, encryptor)
	// trigger_ai_agent starts an agent conversation without ever touching the
	// task's assignee: task-bound, it dispatches straight to
	// agentService.TriggerTaskAssigned; task-less (a cron/api_trigger/
	// predecessor_done trigger with no target task configured) it instead
	// fires a standalone message via agentService.TriggerDirectMessage.
	// Either way, projectRepo resolves the configured member to its AgentID.
	automationConsumer.WithAgentMessaging(projectRepo, triggerGate)
	// update_sprint/complete_sprint dispatch through sprintService (not
	// sprintRepo directly) so they get the same validation/event-publishing
	// side effects as an HTTP-driven change; sprintRepo alone backs
	// resolveSprintFor's task.SprintID lookup for a Task-triggered walk
	// reaching down into its own sprint.
	automationConsumer.WithSprintService(sprintRepo, sprintService)

	// Reads the same StreamAgentConversationStatus stream automationConsumer
	// does (its own independent consumer group), advancing an agent's
	// parallelism queue whenever one of its conversations reaches a terminal
	// status — see worker.AgentQueueConsumer's doc comment.
	agentQueueConsumer := worker.NewAgentQueueConsumer(redisClient, agentRepo, agentService, log)

	// Notifies a conversation's owner when its agent asks them a question
	// (the ask_user_question MCP tool) — detected from the conversation event
	// stream, so no agent-facing API is involved.
	questionConsumer := worker.NewQuestionNotificationConsumer(redisClient, agentRepo, projectRepo, notificationService, log)

	// Forward every recorded activity (task created/updated/deleted, comments,
	// links, etc.) to subscribed plugins. ActivitySvc appends to the
	// StreamPluginEvents Valkey stream; this consumer reads it back and
	// dispatches to the plugin runtime — the API never calls into the plugin
	// runtime directly when recording an activity.
	pluginEventConsumer := worker.NewPluginEventConsumer(redisClient, pluginRuntime, log)

	pluginHandler := handler.NewPluginHandler(pluginService, pluginRuntime, projectRepo).
		WithRouteAuth(tokenManager, apiKeyService, authorizer).
		WithConversationLookup(agentRepo).
		WithMarketplace(marketplaceClient, pluginInstaller, pluginMigrationRunner)

	agentHandler := handler.NewAgentHandler(triggerGate.WrapService(agentService), cfg.AIAgentURL, cfg.AIAgentInternalKey, cfg.Server.PublicURL).
		WithActivityRecorder(activityService).
		WithActivityLister(activityLog).
		WithMemberRepo(projectRepo).
		WithListScoper(authorizer).
		WithGlobalPermissionReader(permissionStore).
		WithAvatarService(attachmentService).
		WithTaskChecker(attachmentsvc.NewTaskOwnerChecker(taskRepo)).
		WithJevProjectService(projectService, encryptor).
		WithCostDisplay(settingsService, authorizer)
	// Git integration: linked repositories, webhook ingest and credential
	// minting. Provider plugins (capability git-provider) are called in-process
	// through the runtime's internal route, never through the HTTP router.
	gitRepoStore := pgRepo.NewGitRepository(db)
	gitService := gitsvc.New(gitRepoStore, gitsvc.NewPluginProviders(pluginRepo, gitsvc.DoerFunc(pluginRuntime.CallInternal))).
		WithPublicURL(cfg.Server.PublicURL).
		WithWebhookBaseURL(cfg.Server.WebhookPublicURL).
		WithAgentNamer(gitAgentLookup{repo: agentRepo}).
		WithAgentDirectory(gitAgentDirectory{repo: agentRepo}).
		WithAutomationEmitter(gitAutomationEmitter{pub: publisher}).
		WithTaskGitNotifier(func(ctx context.Context, projectID, taskID uuid.UUID) {
			events.PublishRealtime(ctx, publisher, events.Event{Topic: "git.task.updated", ProjectID: projectID, TaskID: &taskID,
				Payload: map[string]any{"task_id": taskID.String()}})
		})
	// The Git automation nodes (pull request triggers, state condition, merge
	// and comment actions) are core's, so they work the same on every Git
	// platform; the automation engine reaches them next to the plugins' own.
	automationNodes := gitsvc.NewAutomationRuntime(pluginRuntime, gitService)
	automationService.WithPluginNodeResolver(automationNodes)
	automationConsumer.WithPluginRuntime(automationNodes)
	// A deleted project takes its own Git connections with it.
	projectServiceBase.WithDeleteHook(func(ctx context.Context, id uuid.UUID) {
		if err := gitService.PurgeProjectConnections(ctx, id); err != nil {
			log.Warn("git: purging a deleted project's connections", "project_id", id, "error", err)
		}
	})
	// Routes webhook events to agent runs and keeps run status current.
	gitRouter := gitsvc.NewRouter(gitService, gitAgentDirectory{repo: agentRepo}, gitRunStarter{agents: agentService}, gitsvc.RouterOptions{}, log)
	gitHandler := handler.NewGitHandler(gitService).WithAgentLookup(gitAgentLookup{repo: agentRepo}).WithOps(gitService)
	environmentHandler := handler.NewEnvironmentHandler(environmentService, cfg.AIAgentInternalKey).
		WithListScoper(authorizer).
		WithDeploymentConfig(cfg.SSHBastionHost, cfg.PortForwardHost).
		WithDockerInSandbox(cfg.DockerInSandbox)
	// Sites: the Astro-website domain. CreateSite writes the row and queues
	// the environment through environmentService; the provisioning worker
	// below finishes the job off the request path (scaffold, initial commit,
	// push) using the Git credential minter and the repository store above.
	siteRepo := pgRepo.NewSiteRepository(db)
	siteProvisioner := sitesvc.NewProvisioner(siteRepo, environmentService, gitService, gitRepoStore, log).
		WithPublisher(publisher).
		// The branding pass (migration 000144) reads the favicon's canonical
		// bytes from the same store the request-path service uses.
		WithSiteFiles(storageClient, cfg.Storage.Bucket)
	// The kit pass provisioning runs needs the instance's own origin to write a
	// form's webhook as an absolute URL.
	siteProvisioner.WithSiteAPIOrigin(cfg.Server.PublicURL)
	siteProvisioningWorker := worker.NewSiteProvisioningWorker(siteRepo, siteProvisioner, log)
	// The request-path service behind /sites: CreateSite writes the row and
	// queues the environment through environmentService; the worker above
	// finishes provisioning off it. Same encryptor as the environments', so
	// publish targets' secrets seal exactly like secret_key_encrypted. Same
	// publisher, so site.created/updated/deleted reach the activity log and
	// ChannelRealtime (site.* topics — see events/topics.go).
	siteService := sitesvc.New(siteRepo, environmentService).
		WithLogger(log).
		WithEncryptor(encryptor).
		WithPublisher(publisher).
		// The content pipeline (slice B): schema dumps and entry saves run
		// inside the site's environment, saves auto-commit through the same
		// Git credential minter and repository store the provisioner uses.
		WithContent(environmentService, gitService, gitRepoStore).
		// The image library's AI entry (slice K): the same admin-configured
		// provider the chat agent's generate_image tool answers through.
		WithImageGen(imageProviderService).
		// Leads (slice D, extended by H): a lead is a task — the intake
		// provisions an api_trigger → anti-spam conditions → create_task →
		// notify automation through the automation engine, its inbox task
		// through the task service, and resolves routing assignees and
		// notification recipients through the project member repository.
		WithLeads(automationService, taskService, projectRepo).
		// Routing a form's leads into another project is a cross-project write, so
		// it asks the super admin's allow-list (migration 000155) as well as the
		// caller's membership: the cached service answers from the project's kind and
		// the grant table, and refuses when either is missing.
		WithCrossProjectGate(projectService).
		// lead_task 2.0 (migration 000156): the task type is validated against
		// the receiver's catalog, and a notification route writes through the
		// receiver's sendable mailbox.
		WithLeadTaskTypes(taskService).
		WithLeadMailboxes(mailService).
		// Interstorm hosting (slice F, variant A): 'interstorm'-hosted sites publish
		// into the shared hosting volume and the gateway Caddy picks them
		// up through its admin API. Empty BaseDomain keeps the feature off.
		WithInterstormHosting(cfg.Sites.BaseDomain, cfg.Sites.HostingDir, caddyGateway).
		// The studio's live preview (port-forward/TLS plan): on an https
		// instance the dev server is proxied through the same gateway behind a
		// per-forward hostname, so the frame never mixes schemes; elsewhere the
		// published host:port is the answer.
		WithPreviewConfig(cfg.Server.PublicURL, cfg.PortForwardHost, cfg.SandboxNamespace).
		WithPublicIP(cfg.Sites.PublicIP).
		// SSH web-server wizard (slice F, variant B): fingerprints the
		// web server on an ssh publish target, writes the domain's vhost
		// and attempts the ACME certificate.
		WithSSHWebServer(platformwebserver.New(nil)).
		// The site's canonical files (migrations 000144/000146): the favicon
		// and the AI-materials documents live under 'sites/<siteID>/...' in
		// the same object store attachments use, and a document's text is
		// read by the same extractor a conversation upload runs through.
		WithSiteFiles(storageClient, cfg.Storage.Bucket).
		WithSiteDocuments(uploadExtractor, attachmentService).
		// The site kit writes forms.json with an absolute webhook URL, so it
		// needs the instance's own origin.
		WithSiteAPIOrigin(cfg.Server.PublicURL)
	// Auto-deploy (slice G): the Git router's push events trigger the
	// site service's auto-deploy for the site behind the pushed repository
	// — best-effort; errors only log, the router's agent routing never
	// depends on it.
	gitRouter.WithPushHook(func(ctx context.Context, repositoryID uuid.UUID, ref, sha string) {
		if err := siteService.AutoDeployOnPush(ctx, repositoryID, ref, sha); err != nil {
			log.Warn("site auto-deploy on push", "repository_id", repositoryID, "error", err)
		}
	})
	siteHandler := handler.NewSiteHandler(siteService)
	annotationHandler := handler.NewAnnotationHandler(annotationService).
		WithAnnotationListScoper(authorizer).
		WithAvatarService(attachmentService).
		WithMemberRepo(projectRepo)
	convHandler := handler.NewConversationHandler(agentService).WithMemberRepo(projectRepo).WithConversationListScoper(authorizer).WithAttachmentService(attachmentService).WithPreviewService(previewService).WithImageService(imageProviderService).WithCostDisplay(settingsService, authorizer)
	automationHandler := handler.NewAutomationHandler(automationService).WithPluginRuntime(automationNodes).WithAutomationListScoper(authorizer)

	// --- Handlers -----------------------------------------------------------
	cookieCfg := handler.CookieConfig{
		Secure:            cfg.Server.CookieSecure,
		AccessTTL:         cfg.JWT.AccessTTL,
		RefreshTTL:        cfg.JWT.RefreshTTL,
		RefreshSessionTTL: cfg.JWT.RefreshSessionTTL,
	}

	authHandler := handler.NewAuthHandler(authService, cookieCfg).WithPasskeyLogin(authService)
	deps := router.Deps{
		TokenManager:        tokenManager,
		APIKeyAuth:          apiKeyService,
		IAM:                 authorizer,
		AgentEnvironments:   httpmw.AgentRepoLookups{Repo: agentRepo},
		AgentScopes:         httpmw.AgentRepoLookups{Repo: agentRepo},
		MemberPrincipals:    httpmw.MemberRepoLookup{Repo: projectRepo},
		ChangeHeads:         publisher,
		TaskNumbers:         taskRepo,
		Conversations:       agentRepo,
		SessionEnvironments: httpmw.AgentRepoLookups{Repo: agentRepo},
		// The sites module gate (migration 000155): read off the cached project
		// entity, so a super admin flipping sites_enabled takes effect as soon as
		// the access endpoint drops that cache entry (see WithProjectAccessService).
		SiteModules: projectService,
		// The cross-project allow-list gate (migration 000155): the same cached
		// project entity answers the acting project's kind, and the grant itself is
		// read straight from the table, so revoking one bites on the next request.
		CrossAccess:     projectService,
		Health:          handler.NewHealthHandler(),
		Version:         handler.NewVersionHandler(cfg.Release, cacheStore, log),
		Auth:            authHandler,
		SSO:             handler.NewSSOHandler(ssoService, authHandler, cfg.Server.PublicURL),
		MFA:             handler.NewMFAHandler(mfaService, userRepo).WithLoginThrottle(loginThrottle),
		User:            handler.NewUserHandler(userService, authService).WithAvatarService(attachmentService),
		Role:            handler.NewRoleHandler(roleService),
		RoleAttachments: httpmw.NewRoleServiceAttachments(roleService),
		ProjectActivity: handler.NewProjectActivityHandler(activityLog, attachmentService),
		ProjectExport:   handler.NewProjectExportHandler(projectExportService),
		Project: handler.NewProjectHandler(
			projectService,
			authorizer,
			handler.WithProjectDefaultViews(viewService, taskService),
			handler.WithProjectStatsServices(taskService, userService),
			handler.WithProjectTaskScoper(authorizer),
			handler.WithProjectAvatarService(attachmentService),
			// projectService, the cached wrapper — not projectServiceBase.
			// UpdateJevConfig writes credentials that every read path then
			// reads back off a cached *projectdom.Project (this handler's own
			// TestJevConfig/GetProject, and the Jev-dependent workers), so a
			// write through the base service would leave save-then-test
			// exercising the credentials the caller just replaced. The
			// wrapper's UpdateJevConfig delegates and drops the cache entry;
			// it picks up the method by assertion, so projectdom.Service
			// still doesn't carry it and its mocks are unaffected (see
			// WithProjectJevConfigService's doc comment).
			handler.WithProjectJevConfigService(projectService, encryptor),
			// Soft section toggles (growth-plan slice E): same cached-wrapper
			// assertion trick as the Jev config service — UpdateSections drops the
			// project cache entry the sidebar's nav reads, without projectdom.Service
			// widening (see WithProjectSectionsService's doc comment).
			handler.WithProjectSectionsService(projectService),
			// Super admin's access surface (migration 000155): the project kind, the
			// sites module flag and the cross-project allow-list. Again the cached
			// wrapper, because the sites gate answers from the cached project entity
			// — UpdateAccess drops that entry (see WithProjectAccessService).
			handler.WithProjectAccessService(projectService),
			// The cross-access roster reads the task schema (types/statuses) of a
			// granted foreign project: the target is never the project the caller
			// derives rights in, so this rides the task service directly rather
			// than that project's IAM.
			handler.WithProjectRosterService(taskService),
		),
		Task: handler.NewTaskHandler(taskService, viewService, activityService,
			handler.WithTaskListScoper(authorizer),
			handler.WithTaskPublisher(publisher),
			handler.WithTaskAssignedProjectService(projectService),
			handler.WithTaskAvatarService(attachmentService),
			handler.WithTaskNotificationService(notificationService),
			handler.WithTaskAutofillRepository(taskRepo),
			handler.WithTaskMemberRepository(projectRepo)),
		Sprint: handler.NewSprintHandler(sprintService, viewService,
			handler.WithSprintListScoper(authorizer),
			handler.WithSprintDefaultTaskTypes(taskService),
			handler.WithSprintDefaultTaskStatuses(taskService),
		),
		View:       handler.NewViewHandler(viewService).WithViewListScoper(authorizer),
		Attachment: handler.NewAttachmentHandler(attachmentService).WithPreviewService(previewService),
		Document: handler.NewDocumentHandler(docService, docActivityService).
			WithDocListScoper(authorizer).
			WithDocAuthorizer(authorizer).
			WithDocChanges(docsvc.NewChangesService(docRepo)).
			WithDocAvatarService(attachmentService).
			WithDocNotificationService(notificationService),
		DocFile:          handler.NewDocFileHandler(attachmentService),
		Notification:     handler.NewNotificationHandler(notificationService, handler.WithNotificationAvatarService(attachmentService)),
		Meeting:          meetingHandler,
		MeetingProviders: meetingProviderHandler,
		ImageProviders:   imageProviderHandler,
		APIKey:           handler.NewAPIKeyHandler(apiKeyService),
		ServiceAccount:   handler.NewServiceAccountHandler(serviceAccountService, apiKeyService).WithAvatarService(attachmentService),
		Skills:           handler.NewSkillsHandler(pluginService, pluginStore),
		SkillPackages:    handler.NewSkillPackageHandler(skillPackageService),
		PluginAssets:     handler.NewPluginAssetsHandler(pluginStore),
		Plugin:           pluginHandler,
		Agent:            agentHandler,
		Environment:      environmentHandler,
		Site:             siteHandler,
		Git:              gitHandler,
		Annotation:       annotationHandler,
		Conversation:     convHandler,
		Automation:       automationHandler,
		AutomationBlocks: handler.NewAutomationBlockHandler(blockSettingsService),
		Docauto:          handler.NewDocautoHandler(docautoService),
		DocautoProviders: handler.NewDocautoProviderHandler(docautoProviders),
		Settings:         handler.NewSettingsHandler(settingsService).WithAvatarService(attachmentService).WithUserRepo(userRepo).WithFeedbackReady(feedbackService.Ready),
		Feedback:         feedbackHandler,
		LLMCatalog:       handler.NewLLMCatalogHandler(llmCatalogService),
		Embedding:        handler.NewEmbeddingHandler(embeddingService),
		Rag:              ragHandler,
		// The agents' web tools and the admin row that configures them. Both nil
		// when the search client could not be built, which leaves the routes
		// unregistered rather than answering an error for every query.
		WebSearch:          webSearchHandler,
		WebSearchSettings:  webSearchSettingsHandler,
		Knowledge:          knowledgeHandler,
		SQLConn:            sqlConnectionHandler,
		Onec:               onecConnectionHandler,
		Drive:              driveHandler,
		Mail:               mailHandler,
		HTTPSecret:         httpSecretHandler,
		APICalls:           apiCallHandler,
		Log:                log,
		CORSAllowedOrigins: cfg.Server.CORSAllowedOrigins,
		AuthRateLimit:      cfg.Server.AuthRateLimit,
	}

	httpmw.SetTrustedProxyHops(cfg.Server.TrustedProxyHops)
	engine := router.New(deps)

	srv := &http.Server{
		Addr:         ":" + cfg.Server.Port,
		Handler:      engine,
		ReadTimeout:  15 * time.Second,
		WriteTimeout: 15 * time.Second,
		IdleTimeout:  60 * time.Second,
	}

	return &App{server: srv, publisher: publisher, activityConsumer: activityConsumer, notificationConsumer: notificationConsumer, pluginEventConsumer: pluginEventConsumer, environmentConsumer: environmentConsumer, projectExportConsumer: projectExportConsumer, automationConsumer: automationConsumer, taskAutofillConsumer: taskAutofillConsumer, taskAutoAssignConsumer: taskAutoAssignConsumer, agentQueueConsumer: agentQueueConsumer, questionConsumer: questionConsumer, dueDateScheduler: dueDateScheduler, automationRunPurger: automationRunPurger, cronScheduler: cronScheduler, changeReconciler: changeReconciler, docHashBackfill: docHashBackfill, waitScheduler: waitScheduler, mailSyncWorker: mailSyncWorker, feedbackWorker: feedbackWorker, gitRouter: gitRouter, kbDB: kbDB, kbIngestWorker: kbIngestWorker, kbSyncWorker: kbSyncWorker, meetingProcessingWorker: meetingProcessingWorker, meetingRetentionWorker: meetingRetentionWorker, meetingProtocolWorker: meetingProtocolWorker, siteProvisioningWorker: siteProvisioningWorker, siteService: siteService, log: log}, nil
}

// platformActionsReader lists a user's or agent's effective platform-level
// IAM actions (iam.Authorizer.EffectiveActions with no project) for the
// /users/me and /agents/me global-permissions endpoints.
type platformActionsReader struct{ a *iam.Authorizer }

func (r platformActionsReader) list(ctx context.Context, p iam.Principal) ([]iam.Action, error) {
	acts, err := r.a.EffectiveActions(ctx, p, "")
	if err != nil {
		return nil, err
	}
	out := make([]iam.Action, len(acts))
	for i, a := range acts {
		out[i] = iam.Action(a)
	}
	return out, nil
}

// ListGlobalPermissions lists a user's platform-level actions.
func (r platformActionsReader) ListGlobalPermissions(ctx context.Context, userID uuid.UUID) ([]iam.Action, error) {
	return r.list(ctx, iam.User(userID.String()))
}

// ListAgentGlobalPermissions lists an agent's platform-level actions.
func (r platformActionsReader) ListAgentGlobalPermissions(ctx context.Context, agentID uuid.UUID) ([]iam.Action, error) {
	return r.list(ctx, iam.Agent(agentID.String()))
}

// Run starts the activity consumers and the HTTP server.
// It returns when the server stops.
func (a *App) Run() error {
	a.log.Info("starting server", "addr", a.server.Addr)
	a.activityConsumer.Start(context.Background())
	a.notificationConsumer.Start(context.Background())
	a.pluginEventConsumer.Start(context.Background())
	a.environmentConsumer.Start(context.Background())
	a.projectExportConsumer.Start(context.Background())
	a.automationConsumer.Start(context.Background())
	a.taskAutofillConsumer.Start(context.Background())
	a.taskAutoAssignConsumer.Start(context.Background())
	a.agentQueueConsumer.Start(context.Background())
	a.questionConsumer.Start(context.Background())
	a.dueDateScheduler.Start(context.Background())
	if a.automationRunPurger != nil {
		a.automationRunPurger.Start(context.Background())
	}
	a.cronScheduler.Start(context.Background())
	if a.changeReconciler != nil {
		a.changeReconciler.Start(context.Background())
	}
	a.docHashBackfill.Start(context.Background())
	a.waitScheduler.Start(context.Background())
	a.mailSyncWorker.Start(context.Background())
	a.feedbackWorker.Start(context.Background())
	if a.kbIngestWorker != nil {
		a.kbIngestWorker.Start(context.Background())
	}
	if a.kbSyncWorker != nil {
		a.kbSyncWorker.Start()
	}
	if a.meetingProcessingWorker != nil {
		a.meetingProcessingWorker.Start(context.Background())
	}
	if a.meetingRetentionWorker != nil {
		a.meetingRetentionWorker.Start(context.Background())
	}
	if a.meetingProtocolWorker != nil {
		a.meetingProtocolWorker.Start(context.Background())
	}
	a.siteProvisioningWorker.Start(context.Background())
	// The publish queue is in-process state, so a restart has to rebuild it:
	// close the ledger rows the old process abandoned and re-queue the sites
	// whose workspace is ahead of what is live. Off the listen path — it execs
	// into environments and must not hold the port.
	if a.siteService != nil {
		go a.siteService.ReconcilePublishQueue(context.Background())
	}
	gitCtx, stop := context.WithCancel(context.Background())
	a.stopGitRouter = stop
	go a.gitRouter.Run(gitCtx, 0)
	return a.server.ListenAndServe()
}

// Shutdown gracefully stops the server with the given timeout.
func (a *App) Shutdown(ctx context.Context) error {
	a.log.Info("shutting down server")
	a.activityConsumer.Stop()
	a.notificationConsumer.Stop()
	a.pluginEventConsumer.Stop()
	a.environmentConsumer.Stop()
	a.projectExportConsumer.Stop()
	a.automationConsumer.Stop()
	a.taskAutofillConsumer.Stop()
	a.taskAutoAssignConsumer.Stop()
	a.agentQueueConsumer.Stop()
	a.questionConsumer.Stop()
	a.dueDateScheduler.Stop()
	if a.automationRunPurger != nil {
		a.automationRunPurger.Stop()
	}
	a.cronScheduler.Stop()
	if a.changeReconciler != nil {
		a.changeReconciler.Stop()
	}
	a.docHashBackfill.Stop()
	a.waitScheduler.Stop()
	a.mailSyncWorker.Stop()
	a.feedbackWorker.Stop()
	if a.kbIngestWorker != nil {
		a.kbIngestWorker.Stop()
	}
	if a.kbSyncWorker != nil {
		a.kbSyncWorker.Stop()
	}
	if a.meetingProcessingWorker != nil {
		a.meetingProcessingWorker.Stop()
	}
	if a.meetingRetentionWorker != nil {
		a.meetingRetentionWorker.Stop()
	}
	if a.meetingProtocolWorker != nil {
		a.meetingProtocolWorker.Stop()
	}
	a.siteProvisioningWorker.Stop()
	if a.stopGitRouter != nil {
		a.stopGitRouter()
	}
	if a.publisher != nil {
		a.publisher.Close()
	}
	if a.kbDB != nil {
		if err := a.kbDB.Close(); err != nil {
			a.log.Warn("closing knowledge base database", "error", err)
		}
	}
	return a.server.Shutdown(ctx)
}
