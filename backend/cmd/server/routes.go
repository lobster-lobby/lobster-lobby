package main

import (
	"context"

	"github.com/gin-gonic/gin"
	"go.uber.org/zap"

	"github.com/lobster-lobby/lobster-lobby/config"
	"github.com/lobster-lobby/lobster-lobby/handlers"
	"github.com/lobster-lobby/lobster-lobby/middleware"
	"github.com/lobster-lobby/lobster-lobby/repository"
	"github.com/lobster-lobby/lobster-lobby/services"
)

type appDeps struct {
	userRepo     *repository.UserRepository
	apiKeyRepo   *repository.APIKeyRepository
	policyRepo   *repository.PolicyRepository
	jwtSvc       *services.JWTService
	apiKeySvc    *services.APIKeyService
	searchSvc    *services.SearchService
	rateLimiter  *middleware.RateLimiter
	auth         *handlers.AuthHandler
	users        *handlers.UserHandler
	policies     *handlers.PolicyHandler
	campaigns    *handlers.CampaignHandler
	campComments *handlers.CampaignCommentHandler
	campEvents   *handlers.CampaignEventHandler
	campActivity *handlers.CampaignActivityHandler
	apiKeys      *handlers.APIKeyHandler
	dashboard    *handlers.DashboardHandler
	search       *handlers.SearchHandler
	debate       *handlers.DebateHandler
	debates      *handlers.DebatesHandler
	moderation   *handlers.ModerationHandler
	research     *handlers.ResearchHandler
	summary      *handlers.SummaryHandler
	nominations  *handlers.NominationHandler
	reps         *handlers.RepresentativeHandler
	assets       *handlers.AssetHandler
	polls        *handlers.PollsHandler
	drafts       *handlers.DraftsHandler
	crossRefs    *handlers.CrossReferenceHandler
}

type indexEnsurer struct {
	name string
	fn   func(context.Context) error
}

func initApp(ctx context.Context, cfg *config.Config, mongo *repository.MongoDB, logger *zap.Logger) *appDeps {
	userRepo := repository.NewUserRepository(mongo)
	refreshTokenRepo := repository.NewRefreshTokenRepository(mongo)
	policyRepo := repository.NewPolicyRepository(mongo)
	campaignRepo := repository.NewCampaignRepository(mongo)
	apiKeyRepo := repository.NewAPIKeyRepository(mongo)
	reputationRepo := repository.NewReputationRepository(mongo)
	commentRepo := repository.NewCommentRepository(mongo)
	activityRepo := repository.NewActivityRepository(mongo)
	campaignActivityRepo := repository.NewCampaignActivityRepository(mongo)
	campaignCommentRepo := repository.NewCampaignCommentRepository(mongo)
	campaignEventRepo := repository.NewCampaignEventRepository(mongo)
	researchRepo := repository.NewResearchRepository(mongo)
	nominationRepo := repository.NewNominationRepository(mongo)
	summaryRepo := repository.NewSummaryPointRepository(mongo)
	repRepo := repository.NewRepresentativeRepository(mongo)
	votingRecordRepo := repository.NewVotingRecordRepository(mongo)
	assetRepo := repository.NewAssetRepository(mongo)
	debateRepo := repository.NewDebateRepository(mongo)
	pollRepo := repository.NewPollRepository(mongo)
	draftRepo := repository.NewDraftRepository(mongo)
	crossRefRepo := repository.NewCrossReferenceRepository(mongo)

	ensureAllIndexes(ctx, logger, []indexEnsurer{
		{"user", userRepo.EnsureIndexes},
		{"refresh token", refreshTokenRepo.EnsureIndexes},
		{"policy", policyRepo.EnsureIndexes},
		{"API key", apiKeyRepo.EnsureIndexes},
		{"reputation", reputationRepo.EnsureIndexes},
		{"campaign", campaignRepo.EnsureIndexes},
		{"comment", commentRepo.EnsureIndexes},
		{"campaign activity", campaignActivityRepo.EnsureIndexes},
		{"campaign comment", campaignCommentRepo.EnsureIndexes},
		{"campaign event", campaignEventRepo.EnsureIndexes},
		{"research", researchRepo.EnsureIndexes},
		{"nomination", nominationRepo.EnsureIndexes},
		{"summary", summaryRepo.EnsureIndexes},
		{"representative", repRepo.EnsureIndexes},
		{"voting record", votingRecordRepo.EnsureIndexes},
		{"asset", assetRepo.EnsureIndexes},
		{"debate", debateRepo.EnsureIndexes},
		{"poll", pollRepo.EnsureIndexes},
		{"draft", draftRepo.EnsureIndexes},
		{"cross-reference", crossRefRepo.EnsureIndexes},
	})

	jwtSvc := services.NewJWTService(cfg.JWTSecret)
	apiKeySvc := services.NewAPIKeyService()
	reputationSvc := services.NewReputationService(reputationRepo, userRepo)
	searchSvc := services.NewSearchService(cfg.MeilisearchURL, cfg.MeilisearchKey, logger)
	repSvc := services.NewRepresentativeService(repRepo, cfg.GoogleCivicAPIKey)

	return &appDeps{
		userRepo:     userRepo,
		apiKeyRepo:   apiKeyRepo,
		policyRepo:   policyRepo,
		jwtSvc:       jwtSvc,
		apiKeySvc:    apiKeySvc,
		searchSvc:    searchSvc,
		rateLimiter:  middleware.NewRateLimiter(),
		auth:         handlers.NewAuthHandler(userRepo, refreshTokenRepo, jwtSvc, cfg.Env),
		users:        handlers.NewUserHandler(userRepo, activityRepo),
		policies:     handlers.NewPolicyHandler(policyRepo, userRepo, jwtSvc, logger, reputationSvc, searchSvc),
		campaigns:    handlers.NewCampaignHandler(campaignRepo, policyRepo, userRepo, campaignEventRepo, jwtSvc, reputationSvc, logger),
		campComments: handlers.NewCampaignCommentHandler(campaignCommentRepo, campaignRepo, userRepo, campaignEventRepo, campaignActivityRepo, logger),
		campEvents:   handlers.NewCampaignEventHandler(campaignEventRepo, campaignRepo, logger),
		campActivity: handlers.NewCampaignActivityHandler(campaignActivityRepo, campaignRepo, logger),
		apiKeys:      handlers.NewAPIKeyHandler(apiKeyRepo, apiKeySvc),
		dashboard:    handlers.NewDashboardHandler(userRepo, policyRepo, activityRepo, reputationSvc, logger),
		search:       handlers.NewSearchHandler(searchSvc, logger),
		debate:       handlers.NewDebateHandler(commentRepo, policyRepo, logger, reputationSvc),
		debates:      handlers.NewDebatesHandler(debateRepo, userRepo, logger, reputationSvc),
		moderation:   handlers.NewModerationHandler(debateRepo, userRepo, logger),
		research:     handlers.NewResearchHandler(researchRepo, policyRepo, logger),
		summary:      handlers.NewSummaryHandler(summaryRepo, commentRepo, policyRepo, userRepo, logger, reputationSvc),
		nominations:  handlers.NewNominationHandler(nominationRepo, policyRepo, userRepo, logger),
		reps:         handlers.NewRepresentativeHandler(repRepo, votingRecordRepo, repSvc, logger),
		assets:       handlers.NewAssetHandler(assetRepo, campaignRepo, userRepo, campaignEventRepo, campaignActivityRepo, logger),
		polls:        handlers.NewPollsHandler(pollRepo, userRepo, logger),
		drafts:       handlers.NewDraftsHandler(draftRepo, userRepo, logger),
		crossRefs:    handlers.NewCrossReferenceHandler(crossRefRepo, logger),
	}
}

func ensureAllIndexes(ctx context.Context, logger *zap.Logger, ensurers []indexEnsurer) {
	for _, e := range ensurers {
		if err := e.fn(ctx); err != nil {
			logger.Warn("failed to ensure indexes", zap.String("collection", e.name), zap.Error(err))
		}
	}
}

func newRouter(cfg *config.Config, deps *appDeps, logger *zap.Logger) *gin.Engine {
	if cfg.Env != "development" {
		gin.SetMode(gin.ReleaseMode)
	}

	r := gin.New()
	r.Use(middleware.RequestID())
	r.Use(middleware.Recovery(logger))
	r.Use(middleware.Logger(logger))
	r.Use(middleware.SecurityHeaders(cfg.Env))
	r.Use(middleware.CORS(cfg.CORSOrigins))

	r.GET("/health", handlers.Health)
	r.GET("/api/health", handlers.Health)
	r.GET("/api/docs/*filepath", handlers.SwaggerDocs())

	api := r.Group("/api")
	registerAuthAndUserRoutes(api, deps)
	registerPolicyRoutes(api, deps)
	registerCampaignRoutes(api, deps)
	registerCommunityRoutes(api, deps)

	if cfg.StaticDir != "" {
		r.Static("/assets", cfg.StaticDir+"/assets")
		r.StaticFile("/favicon.ico", cfg.StaticDir+"/favicon.ico")
		r.StaticFile("/favicon.svg", cfg.StaticDir+"/favicon.svg")
		r.NoRoute(func(c *gin.Context) {
			c.File(cfg.StaticDir + "/index.html")
		})
		logger.Info("serving static files", zap.String("dir", cfg.StaticDir))
	}

	return r
}

func registerAuthAndUserRoutes(api *gin.RouterGroup, d *appDeps) {
	requireAuth := middleware.RequireAuth(d.jwtSvc, d.apiKeyRepo, d.apiKeySvc)
	optionalAuth := middleware.OptionalAuth(d.jwtSvc, d.apiKeyRepo, d.apiKeySvc)

	auth := api.Group("/auth")
	auth.POST("/register", d.auth.Register)
	auth.POST("/login", d.auth.Login)
	auth.POST("/refresh", d.auth.Refresh)
	auth.POST("/logout", d.auth.Logout)
	auth.GET("/me", requireAuth, d.auth.Me)

	users := api.Group("/users")
	users.GET("/:username", optionalAuth, d.users.GetProfile)
	users.PUT("/me", requireAuth, d.users.UpdateProfile)
	users.PUT("/me/password", requireAuth, d.users.ChangePassword)
	users.DELETE("/me", requireAuth, d.users.DeleteAccount)
}

func registerPolicyRoutes(api *gin.RouterGroup, d *appDeps) {
	requireAuth := middleware.RequireAuth(d.jwtSvc, d.apiKeyRepo, d.apiKeySvc)
	optionalAuth := middleware.OptionalAuth(d.jwtSvc, d.apiKeyRepo, d.apiKeySvc)

	policies := api.Group("/policies")
	policies.Use(middleware.RateLimit(d.rateLimiter))

	policies.POST("", requireAuth, d.policies.Create)
	policies.POST("/check-similar", requireAuth, d.policies.CheckSimilar)
	policies.GET("", optionalAuth, d.policies.List)
	policies.GET("/:id", optionalAuth, d.policies.Get)
	policies.PATCH("/:id", requireAuth, d.policies.Update)
	policies.DELETE("/:id", requireAuth, d.policies.Delete)
	policies.POST("/:id/bookmark", requireAuth, d.dashboard.BookmarkToggle)
	policies.POST("/:id/amendments", requireAuth, d.policies.CreateAmendment)
	policies.GET("/:id/campaigns", d.campaigns.ListByPolicy)

	// Debate routes
	policies.POST("/:id/debate", requireAuth, d.debate.CreateComment)
	policies.GET("/:id/debate", optionalAuth, d.debate.ListComments)
	policies.GET("/:id/debate/:commentId/replies", optionalAuth, d.debate.GetReplies)
	policies.PATCH("/:id/debate/:commentId", requireAuth, d.debate.EditComment)
	policies.POST("/:id/debate/:commentId/react", requireAuth, d.debate.ReactToComment)
	policies.POST("/:id/stance", requireAuth, d.debate.SetStance)
	policies.GET("/:id/stance", optionalAuth, d.debate.GetStance)

	// Summary / bridging routes
	policies.GET("/:id/debate/summary", optionalAuth, d.summary.ListSummary)
	policies.POST("/:id/debate/summary", requireAuth, d.summary.CreatePoint)
	policies.POST("/:id/debate/summary/:pointId/endorse", requireAuth, d.summary.EndorsePoint)
	policies.DELETE("/:id/debate/summary/:pointId/endorse", requireAuth, d.summary.RemoveEndorsement)

	// Nomination / campaign-readiness routes
	policies.POST("/:id/nominate-for-campaign", requireAuth, d.nominations.Nominate)
	policies.POST("/:id/nominate-for-campaign/endorse", requireAuth, d.nominations.Endorse)
	policies.GET("/:id/campaign-readiness", d.nominations.CampaignReadiness)

	// Research routes
	policies.POST("/:id/research", requireAuth, d.research.Create)
	policies.GET("/:id/research", optionalAuth, d.research.List)
	policies.GET("/:id/research/:researchId", optionalAuth, d.research.GetByID)
	policies.PATCH("/:id/research/:researchId", requireAuth, d.research.Update)
	policies.POST("/:id/research/:researchId/vote", requireAuth, d.research.Vote)

	// Voting records, polls, and drafts for a policy
	policies.GET("/:id/votes", d.reps.ListVotesByPolicy)
	policies.GET("/:id/polls", optionalAuth, d.polls.ListByPolicy)
	policies.POST("/:id/polls", requireAuth, d.polls.Create)
	policies.GET("/:id/drafts", optionalAuth, d.drafts.ListByPolicy)
	policies.POST("/:id/drafts", requireAuth, d.drafts.Create)
}

func registerCampaignRoutes(api *gin.RouterGroup, d *appDeps) {
	requireAuth := middleware.RequireAuth(d.jwtSvc, d.apiKeyRepo, d.apiKeySvc)
	optionalAuth := middleware.OptionalAuth(d.jwtSvc, d.apiKeyRepo, d.apiKeySvc)

	campaigns := api.Group("/campaigns")
	campaigns.Use(middleware.RateLimit(d.rateLimiter))

	campaigns.POST("", requireAuth, d.campaigns.Create)
	campaigns.GET("", d.campaigns.List)
	campaigns.GET("/:id", d.campaigns.Get)
	campaigns.PATCH("/:id", requireAuth, d.campaigns.Update)
	campaigns.PATCH("/:id/status", requireAuth, d.campaigns.UpdateStatus)

	// Campaign assets
	campaigns.POST("/:id/assets", requireAuth, d.assets.CreateTextAsset)
	campaigns.POST("/:id/assets/upload", requireAuth, d.assets.UploadAsset)
	campaigns.GET("/:id/assets", d.assets.List)
	campaigns.GET("/:id/assets/votes", optionalAuth, d.assets.BatchVotes)
	campaigns.GET("/:id/assets/:assetId", optionalAuth, d.assets.Get)
	campaigns.GET("/:id/assets/:assetId/file", d.assets.ServeFile)
	campaigns.POST("/:id/assets/:assetId/download", optionalAuth, d.assets.Download)
	campaigns.POST("/:id/assets/:assetId/vote", requireAuth, d.assets.Vote)
	campaigns.POST("/:id/assets/:assetId/share", requireAuth, d.assets.Share)
	campaigns.PATCH("/:id/assets/:assetId", requireAuth, d.assets.Update)
	campaigns.DELETE("/:id/assets/:assetId", requireAuth, d.assets.Delete)

	// Campaign comments (discussion)
	campaigns.GET("/:id/comments", optionalAuth, d.campComments.List)
	campaigns.POST("/:id/comments", requireAuth, d.campComments.Create)
	campaigns.PUT("/:id/comments/:commentId", requireAuth, d.campComments.Update)
	campaigns.DELETE("/:id/comments/:commentId", requireAuth, d.campComments.Delete)
	campaigns.POST("/:id/comments/:commentId/vote", requireAuth, d.campComments.Vote)
	campaigns.PUT("/:id/comments/:commentId/pin", requireAuth, d.campComments.TogglePin)

	// Campaign events, metrics, activity feed, and reach
	campaigns.GET("/:id/events", d.campEvents.List)
	campaigns.GET("/:id/metrics/activity", d.campEvents.GetActivity)
	campaigns.GET("/:id/activity", d.campActivity.ListActivity)
	campaigns.GET("/:id/reach", d.campActivity.GetReachMetrics)
}

func registerCommunityRoutes(api *gin.RouterGroup, d *appDeps) {
	requireAuth := middleware.RequireAuth(d.jwtSvc, d.apiKeyRepo, d.apiKeySvc)
	optionalAuth := middleware.OptionalAuth(d.jwtSvc, d.apiKeyRepo, d.apiKeySvc)
	requireAdmin := middleware.RequireAdmin(d.userRepo)

	debates := api.Group("/debates")
	debates.Use(middleware.RateLimit(d.rateLimiter))
	debates.POST("", requireAuth, d.debates.CreateDebate)
	debates.GET("", d.debates.ListDebates)
	debates.GET("/:slug", optionalAuth, d.debates.GetDebate)
	debates.POST("/:slug/arguments", requireAuth, d.debates.CreateArgument)
	debates.POST("/:slug/arguments/:id/vote", requireAuth, d.debates.VoteOnArgument)
	debates.POST("/:slug/arguments/:id/flag", requireAuth, d.debates.FlagArgument)

	admin := api.Group("/admin")
	admin.Use(requireAuth, requireAdmin)
	admin.GET("/moderation/queue", d.moderation.GetQueue)
	admin.POST("/moderation/:id/action", d.moderation.TakeAction)

	crossRefs := api.Group("/cross-references")
	crossRefs.Use(middleware.RateLimit(d.rateLimiter))
	crossRefs.POST("", requireAuth, d.crossRefs.Create)
	crossRefs.GET("", d.crossRefs.List)
	crossRefs.DELETE("/:id", requireAuth, d.crossRefs.Delete)

	polls := api.Group("/polls")
	polls.Use(middleware.RateLimit(d.rateLimiter))
	polls.POST("/:id/vote", requireAuth, d.polls.Vote)
	polls.DELETE("/:id", requireAuth, d.polls.Delete)

	drafts := api.Group("/drafts")
	drafts.Use(middleware.RateLimit(d.rateLimiter))
	drafts.PUT("/:id", requireAuth, d.drafts.Update)
	drafts.DELETE("/:id", requireAuth, d.drafts.Delete)
	drafts.POST("/:id/endorse", requireAuth, d.drafts.Endorse)
	drafts.GET("/:id/comments", optionalAuth, d.drafts.ListComments)
	drafts.POST("/:id/comments", requireAuth, d.drafts.AddComment)

	api.GET("/search", d.search.Search)
	api.GET("/bookmarks", requireAuth, d.dashboard.BookmarkList)
	api.GET("/dashboard", requireAuth, d.dashboard.Dashboard)

	reps := api.Group("/representatives")
	reps.Use(middleware.RateLimit(d.rateLimiter))
	reps.GET("", d.reps.List)
	reps.POST("", requireAuth, requireAdmin, d.reps.Create)
	reps.GET("/:id", d.reps.GetByID)
	reps.PUT("/:id", requireAuth, requireAdmin, d.reps.Update)
	reps.DELETE("/:id", requireAuth, requireAdmin, d.reps.Delete)
	reps.GET("/:id/votes", d.reps.ListVotes)
	reps.POST("/:id/votes", requireAuth, requireAdmin, d.reps.RecordVote)

	keys := api.Group("/keys")
	keys.Use(requireAuth, middleware.RateLimit(d.rateLimiter))
	keys.POST("", d.apiKeys.Create)
	keys.GET("", d.apiKeys.List)
	keys.DELETE("/:id", d.apiKeys.Delete)
}
