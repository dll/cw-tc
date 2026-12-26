// Package api 装配 HTTP 路由与处理器。
//
// 统一响应信封与 ccit 保持一致：{"code":0,"data":{...}} / 出错时 code != 0。
package api

import (
	"context"
	"database/sql"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/cw-tc/server/internal/config"
	"github.com/cw-tc/server/internal/cosstore"
	"github.com/cw-tc/server/internal/identity"
	"github.com/cw-tc/server/internal/platform/clock"
	"github.com/cw-tc/server/internal/platform/db"
	platformredis "github.com/cw-tc/server/internal/platform/redis"
	"github.com/cw-tc/server/internal/ratelimit"
	"github.com/cw-tc/server/internal/redact"
	smsprovider "github.com/cw-tc/server/internal/sms"
)

// Version 为构建版本，发布时由 -ldflags 注入（见 Makefile）。
var Version = "dev"

// StartedAt 记录进程启动时间，用于健康检查报告运行时长。
var StartedAt = time.Now()

// Server 持有路由所需的依赖。
type Server struct {
	cfg         *config.Config
	identity    *identity.Service
	database    db.Pinger
	dbConn      *sql.DB
	rateLimiter ratelimit.Limiter
	sms         *identity.SMSService
	smsSender   interface {
		Send(context.Context, string, string) error
	}
	cosStore *cosstore.Store

	// COS 可用性探测缓存（欠费/停服时自动回退文件服务，见 cosAvailable）。
	cosProbeMu sync.Mutex
	cosProbes  map[string]cosProbeResult
	aiLocks    sync.Map // studentID -> chan struct{}，限制同一学员同时 1 路 AI 请求
}

type cosProbeResult struct {
	at time.Time
	ok bool
}

// New 构造 Server。
//
// ⚠️ **生产必须切到 `gin.ReleaseMode`** —— 否则服务跑在 debug 模式：打印路由表、
// 附带调试告警、性能略差（实测本机默认即为 debug）。开发环境保留 debug 便于排错。
func New(cfg *config.Config) *Server {
	if cfg != nil && cfg.IsProduction() {
		gin.SetMode(gin.ReleaseMode)
	}
	s := &Server{cfg: cfg, rateLimiter: ratelimit.NewMemory()}
	if cfg != nil {
		s.cosStore = cosstore.New(cfg.CosSecretID, cfg.CosSecretKey, cfg.CosBucket, cfg.CosRegion)
		if cfg.RedisEnabled() {
			client, err := platformredis.New(cfg.RedisAddr, cfg.RedisPassword, cfg.RedisDB)
			if err != nil {
				slog.Warn("Redis 连接失败，限频降级为进程内", "err", err)
			} else {
				s.rateLimiter = ratelimit.NewFailover(ratelimit.NewRedis(client), s.rateLimiter)
				slog.Info("Redis 限频已启用", "addr", cfg.RedisAddr, "db", cfg.RedisDB)
			}
		}
		if cfg.SMSEnabled() {
			s.sms = identity.NewSMSService()
			s.smsSender = &smsprovider.Tencent{
				SecretID: cfg.SMSSecretID, SecretKey: cfg.SMSSecretKey, SdkAppID: cfg.SMSSdkAppID,
				SignName: cfg.SMSSignName, TemplateID: cfg.SMSTemplateID, Region: cfg.SMSRegion,
			}
		}
	}
	return s
}

type sqlPinger struct{ database *sql.DB }

func (p sqlPinger) Ping(ctx context.Context) error { return p.database.PingContext(ctx) }

func NewWithDatabase(cfg *config.Config, database *sql.DB) *Server {
	server := New(cfg)
	if database != nil {
		server.database = sqlPinger{database: database}
		server.dbConn = database
	}
	return server
}

func NewWithIdentityAndDatabase(cfg *config.Config, service *identity.Service, database *sql.DB) *Server {
	server := NewWithIdentity(cfg, service)
	if database != nil {
		server.database = sqlPinger{database: database}
		server.dbConn = database
	}
	return server
}

func NewWithIdentity(cfg *config.Config, service *identity.Service) *Server {
	server := New(cfg)
	server.identity = service
	return server
}

// WithSMS 注入短信服务，供验证码登录 / 找回 / 换绑使用；未注入时相关接口 fail-closed。
func (s *Server) WithSMS(sms *identity.SMSService) *Server {
	s.sms = sms
	if s.identity != nil {
		s.identity = s.identity.WithSMS(sms)
	}
	return s
}

// envelope 为统一响应信封。
type envelope struct {
	Code int    `json:"code"`
	Data any    `json:"data,omitempty"`
	Msg  string `json:"msg,omitempty"`
}

// Router 构建并返回 gin 引擎。
func (s *Server) Router() *gin.Engine {
	r := gin.New()
	r.Use(gin.Recovery())
	installMiddleware(r, s.accessLog())

	v1 := r.Group("/api/v1")
	v1.POST("/auth/captcha", s.issueCaptcha)
	v1.POST("/auth/captcha/verify", s.verifyCaptcha)
	v1.GET("/me", authRequired(s.identity), s.me)
	v1.POST("/me/identity", authRequired(s.identity), s.completeIdentity)
	v1.POST("/me/password", authRequired(s.identity), s.changePassword)
	v1.GET("/me/courses", authRequired(s.identity), s.listMyCourses)
	v1.GET("/me/scores", authRequired(s.identity), s.listMyScores)
	v1.GET("/me/favorites", authRequired(s.identity), s.listFavorites)
	v1.GET("/notes", authRequired(s.identity), s.listNotes)
	v1.POST("/notes", authRequired(s.identity), s.createNote)
	v1.PATCH("/notes/:id", authRequired(s.identity), s.updateNote)
	v1.DELETE("/notes/:id", authRequired(s.identity), s.deleteNote)
	v1.GET("/me/suggestions", authRequired(s.identity), s.listMySuggestions)
	v1.GET("/me/appeals", authRequired(s.identity), s.listMyAppeals)
	v1.POST("/me/appeals", authRequired(s.identity), s.createMyAppeal)
	v1.POST("/auth/appeal", s.createAnonymousAppeal)
	v1.POST("/me/suggestions", authRequired(s.identity), s.createSuggestion)
	v1.GET("/me/export", authRequired(s.identity), s.exportMyData)
	v1.PUT("/me/courses/:code/progress", authRequired(s.identity), s.reportCourseProgress)
	v1.GET("/me/entitlements", authRequired(s.identity), s.listEntitlements)
	v1.GET("/me/learning-plan", authRequired(s.identity), s.myLearningPlan)
	v1.POST("/auth/sms/send", s.ipRateLimit(20, time.Hour), s.sendSMS)
	v1.POST("/auth/logout-all", s.logoutAll)
	v1.POST("/auth/logout", s.logout)
	v1.POST("/auth/login", s.ipRateLimit(20, time.Minute), s.login)
	v1.POST("/auth/sms-login", s.ipRateLimit(20, time.Minute), s.smsLogin)
	v1.POST("/auth/reset-password", s.resetPassword)
	v1.POST("/auth/password/reset", s.resetPasswordByAdminCode)
	v1.POST("/auth/password/reset-identity", s.resetPasswordByIdentity)
	v1.POST("/auth/register", s.register)
	v1.POST("/me/phone", authRequired(s.identity), s.rebindPhone)
	v1.POST("/me/delete", authRequired(s.identity), s.deleteAccount)
	v1.GET("/me/devices", authRequired(s.identity), s.listDevices)
	v1.POST("/me/devices/:id/revoke", authRequired(s.identity), s.revokeDevice)
	v1.POST("/me/logout-all", authRequired(s.identity), s.logoutAllStudent)
	v1.POST("/promo/validate", s.ipRateLimit(20, time.Minute), authRequired(s.identity), s.validatePromo)
	v1.POST("/orders", authRequired(s.identity), s.createOrder)
	v1.GET("/orders", authRequired(s.identity), s.listMyOrders)
	v1.GET("/me/orders", authRequired(s.identity), s.listMyOrders)
	v1.GET("/orders/:orderNo", authRequired(s.identity), s.getOrder)
	v1.GET("/me/orders/:orderNo", authRequired(s.identity), s.getMyOrder)
	v1.POST("/orders/:orderNo/pay", authRequired(s.identity), s.preparePayment)
	v1.POST("/me/orders/:orderNo/pay", authRequired(s.identity), s.continueMyOrderPayment)
	v1.POST("/orders/:orderNo/alipay/precreate", authRequired(s.identity), s.alipayPrecreate)
	v1.POST("/orders/:orderNo/mock-pay", authRequired(s.identity), s.mockPayOrder)
	v1.POST("/orders/:orderNo/cancel", authRequired(s.identity), s.cancelOrder)
	v1.POST("/me/orders/:orderNo/cancel", authRequired(s.identity), s.cancelOrder)
	v1.POST("/orders/:orderNo/refund", authRequired(s.identity), s.refundMyOrder)
	v1.POST("/me/orders/:orderNo/refund", authRequired(s.identity), s.refundMyOrder)
	v1.GET("/orders/:orderNo/refund", authRequired(s.identity), s.myOrderRefundStatus)
	v1.GET("/me/orders/:orderNo/refund", authRequired(s.identity), s.myOrderRefundStatus)
	v1.POST("/exams", authRequired(s.identity), s.startExam)
	v1.GET("/me/exams/ongoing", authRequired(s.identity), s.ongoingExam)
	v1.POST("/ai/ask", authRequired(s.identity), s.askAI)
	v1.POST("/exams/:sessionID/submit", authRequired(s.identity), s.submitExam)
	v1.POST("/exams/:sessionID/takeover", authRequired(s.identity), s.takeoverExam)
	v1.GET("/exams/:sessionID", authRequired(s.identity), s.resumeExam)
	v1.POST("/exams/:sessionID/answers", authRequired(s.identity), s.saveExamAnswer)
	v1.GET("/me/notifications", authRequired(s.identity), s.listNotifications)
	v1.POST("/me/notifications/:id/read", authRequired(s.identity), s.markNotificationRead)
	v1.GET("/me/messages", authRequired(s.identity), s.listNotifications)
	v1.POST("/me/messages/read", authRequired(s.identity), s.markAllNotificationsRead)
	v1.POST("/me/notifications/read", authRequired(s.identity), s.markAllNotificationsRead)
	v1.GET("/me/messages/prefs", authRequired(s.identity), s.getNotificationPrefs)
	v1.PATCH("/me/messages/prefs", authRequired(s.identity), s.updateNotificationPrefs)
	v1.GET("/me/notifications/prefs", authRequired(s.identity), s.getNotificationPrefs)
	v1.PATCH("/me/notifications/prefs", authRequired(s.identity), s.updateNotificationPrefs)
	v1.GET("/me/certs", authRequired(s.identity), s.listMyCerts)
	v1.GET("/me/certs/:certNo", authRequired(s.identity), s.downloadMyCert)
	v1.GET("/me/certs/:certNo/file", authRequired(s.identity), s.downloadMyCert)
	v1.GET("/me/certs/:certNo/download", authRequired(s.identity), s.downloadMyCert)
	v1.POST("/me/certs/:certNo/download", authRequired(s.identity), s.downloadMyCert)
	v1.GET("/me/downloads", authRequired(s.identity), s.listDownloads)
	v1.POST("/me/downloads", authRequired(s.identity), s.requestDownload)
	v1.DELETE("/me/downloads/:lectureNo", authRequired(s.identity), s.deleteDownload)
	v1.POST("/admin/login", s.adminLogin)
	admin := v1.Group("/admin", s.staffRequired)
	// 改密 / 登录对所有内部人员开放；其余后台接口一律要求 ops / super。
	admin.GET("/me", s.adminMe)
	admin.POST("/logout", s.adminLogout)
	admin.POST("/change-password", s.adminChangePassword)
	adminOnly := admin.Group("", s.requireAdmin)
	adminOnly.GET("/courses", s.adminCourses)
	adminOnly.PUT("/courses/:code/cover", s.adminCoverPut)
	adminOnly.DELETE("/courses/:code/cover", s.adminCoverDelete)
	adminOnly.GET("/courses/:code/cover/reviews/:reviewId/preview", s.reviewCoverImage)
	adminOnly.POST("/courses/:code/cover/reviews/:reviewId", s.adminCoverReview)
	adminOnly.POST("/courses/import", s.adminImportCourse)
	adminOnly.POST("/courses/import-package", s.adminImportCoursePackage)
	adminOnly.DELETE("/courses/:code", s.adminDeleteCourse)
	adminOnly.GET("/reviews", s.adminReviewQueue)
	adminOnly.GET("/courses/:code/review", s.adminReviewDetail)
	adminOnly.GET("/courses/:code/checkup", s.adminCourseCheckup)
	adminOnly.GET("/courses/:code/revisions", s.adminCourseRevisions)
	adminOnly.POST("/courses/:code/kb/rebuild", s.adminRebuildKnowledge)
	adminOnly.GET("/kb/status", s.adminKnowledgeStatus)
	adminOnly.GET("/courses/:code/ai-insights", s.adminListAIInsights)
	adminOnly.POST("/courses/:code/ai-insights/generate", s.adminGenerateAIInsight)
	adminOnly.GET("/courses/:code/ai-insights/:id", s.adminAIInsightDetail)
	adminOnly.GET("/ai-drafts", s.adminListAIDrafts)
	adminOnly.GET("/ai-drafts/:id", s.adminAIDraftDetail)
	adminOnly.POST("/ai-drafts/:id/review", s.adminReviewAIDraft)
	adminOnly.POST("/ai-drafts/:id/publish", s.adminPublishAIDraft)
	adminOnly.GET("/ai-drafts/:id/effect", s.adminAIDraftEffect)
	adminOnly.GET("/ai-drafts/:id/export", s.adminExportAIDraft)
	adminOnly.GET("/courses/:code/quality", s.adminCourseQuality)
	adminOnly.POST("/courses/:code/quality", s.adminCourseQualityOverride)
	adminOnly.POST("/batch/courses", s.adminBatchCourses)
	adminOnly.GET("/batch/:batchId", s.adminBatchResult)
	adminOnly.POST("/bulk-courses/publish", s.adminBulkPublishCourses)
	adminOnly.POST("/bulk-courses/unpublish", s.adminBulkUnpublishCourses)
	adminOnly.GET("/orders", s.adminOrderLedger)
	adminOnly.GET("/orders/export", s.adminOrderExport)
	adminOnly.POST("/orders/:orderNo/partial-refund", s.adminPartialRefund)
	adminOnly.GET("/refunds", s.adminRefunds)
	adminOnly.GET("/reconcile", s.adminListReconcile)
	adminOnly.GET("/reconcile/:date", s.adminReconcileDay)
	adminOnly.GET("/reconcile/:date/diff", s.adminReconcileDiffCSV)
	adminOnly.GET("/payments/channels", s.adminPaymentChannels)
	adminOnly.GET("/certs", s.adminCertLedger)
	adminOnly.POST("/certs/:certNo/revoke", s.adminRevokeCert)
	adminOnly.POST("/entitlements", s.adminGrantEntitlement)
	adminOnly.POST("/users/:id/reset-password", s.adminResetStudentPassword)
	adminOnly.POST("/student-discounts", s.adminBatchDiscount)
	adminOnly.POST("/student-grants", s.adminBatchFree)
	adminOnly.GET("/entitlements", s.adminListEntitlements)
	adminOnly.DELETE("/entitlements/:id", s.adminRevokeEntitlementByID)
	adminOnly.POST("/courses/:code/review", s.adminReviewCourse)
	adminOnly.POST("/courses/:code/publish", s.adminPublishCourse)
	adminOnly.POST("/courses/:code/unpublish", s.adminUnpublishCourse)
	adminOnly.POST("/courses/:code/price", s.adminSetPrice)
	adminOnly.POST("/courses/:code/major", s.adminSetCourseMajor)
	adminOnly.POST("/courses/:code/free-preview", s.adminSetCourseFreePreview)
	adminOnly.POST("/broadcasts", s.adminCreateBroadcast)
	adminOnly.POST("/broadcasts/:id/confirm", s.adminConfirmBroadcast)
	adminOnly.GET("/admins", s.requireSuper, s.adminListAdmins)
	adminOnly.POST("/admins", s.requireSuper, s.adminCreateAdmin)
	adminOnly.DELETE("/admins/:id", s.requireSuper, s.adminDisableAdmin)
	adminOnly.POST("/staff", s.adminCreateStaff)
	adminOnly.POST("/staff/:id/disable", s.adminDisableStaff)
	adminOnly.POST("/courses/transfer", s.adminTransferCourse)
	adminOnly.POST("/orders/:orderNo/refund", s.adminRefundOrder)
	adminOnly.GET("/users", s.adminListUsers)
	adminOnly.GET("/users/:id", s.adminUserDetail)
	adminOnly.PATCH("/users/:id/status", s.adminUpdateUserStatus)
	adminOnly.GET("/registration-pending", requireAdminOps(s), s.adminPendingRegistrations)
	adminOnly.GET("/users/:id/reveal", s.adminRevealUser)
	adminOnly.POST("/users/:id/reveal", s.adminRevealUser)
	adminOnly.POST("/users/:id/approve-registration", requireAdminOps(s), s.adminApproveRegistration)
	adminOnly.GET("/deletions", s.adminListDeletions)
	adminOnly.POST("/deletions/:id/approve", s.adminHandleDeletion)
	adminOnly.GET("/appeals", s.adminListAppeals)
	adminOnly.POST("/appeals/:id/handle", s.adminHandleAppeal)
	adminOnly.GET("/promo", s.adminListPromo)
	adminOnly.POST("/promo", s.adminCreatePromo)
	adminOnly.PATCH("/promo/:code", s.adminUpdatePromo)
	adminOnly.GET("/risk", s.adminRiskOverview)
	adminOnly.POST("/risk/blacklist", s.adminAddBlacklist)
	adminOnly.PATCH("/risk/blacklist/:id", s.adminResolveBlacklistAppeal)
	adminOnly.GET("/exams/:id/anomalies", s.adminExamAnomalies)
	adminOnly.POST("/exams/:id/verdict", s.adminExamVerdict)
	adminOnly.GET("/content", s.adminListContent)
	adminOnly.PATCH("/content", s.adminUpdateContent)
	adminOnly.GET("/job-map", s.adminListJobMap)
	adminOnly.PATCH("/job-map", s.adminUpdateJobMap)
	adminOnly.GET("/showcase", s.adminListShowcase)
	adminOnly.PATCH("/showcase", s.adminUpdateShowcase)
	adminOnly.GET("/audit", s.adminAudit)
	adminOnly.GET("/settings", s.requireSuper, s.adminSettings)
	adminOnly.PATCH("/settings", s.requireSuper, s.adminUpdateSetting)
	adminOnly.POST("/exports", s.requireSuper, s.adminExportStudentData)
	adminOnly.GET("/exports", s.requireSuper, s.adminListExports)
	adminOnly.GET("/insights", s.adminInsights)
	adminOnly.GET("/stats/:courseCode", s.adminCourseStats)
	adminOnly.GET("/majors", s.adminListMajors)
	adminOnly.POST("/majors", s.adminCreateMajor)
	adminOnly.PUT("/majors/:id", s.adminUpdateMajor)
	adminOnly.GET("/requests", s.adminListContentRequests)
	adminOnly.POST("/requests/:id/approve", s.adminApproveContentRequest)
	adminOnly.POST("/requests/:id/reject", s.adminRejectContentRequest)
	adminOnly.GET("/comments", s.adminListComments)
	adminOnly.GET("/suggestions", s.adminListSuggestions)
	adminOnly.POST("/suggestions/:id/reply", s.adminReplySuggestion)
	adminOnly.POST("/comments/:id/remove", s.adminRemoveComment)
	adminOnly.GET("/comment-reports", s.adminListCommentReports)
	adminOnly.GET("/discussions", s.adminListDiscussions)
	adminOnly.POST("/ugc/:targetType/:id/remove", s.adminRemoveUGC)
	adminOnly.POST("/ugc/:targetType/:id/restore", s.adminRestoreUGC)
	adminOnly.POST("/comment-reports/:id/handle", s.adminHandleCommentReport)
	adminOnly.POST("/comments/:id/restore", s.adminRestoreComment)
	adminOnly.GET("/operations", s.adminListOperations)
	adminOnly.POST("/operations", s.adminCreateOperation)
	adminOnly.PATCH("/operations/:id", s.adminUpdateOperation)
	adminOnly.DELETE("/operations/:id", s.adminRemoveOperation)
	teacher := v1.Group("/teacher", s.staffRequired)
	teacher.GET("/courses", s.teacherCourses)
	teacher.GET("/courses/:code", s.teacherCourseDetail)
	teacher.PUT("/courses/:code/cover", s.teacherCoverPut)
	teacher.DELETE("/courses/:code/cover", s.teacherCoverDelete)
	teacher.POST("/courses", s.teacherCreateCourse)
	teacher.PUT("/courses/:code", s.teacherUpdateCourse)
	teacher.DELETE("/courses/:code", s.teacherDeleteCourse)
	teacher.POST("/courses/:code/submit", s.teacherSubmitCourse)
	teacher.GET("/courses/:code/content", s.teacherCourseContent)
	teacher.POST("/courses/:code/lectures", s.teacherAddLecture)
	teacher.POST("/courses/:code/lectures/:no/assets", s.teacherUploadAsset)
	teacher.DELETE("/courses/:code/lectures/:no/assets/:assetID", s.teacherDeleteAsset)
	teacher.GET("/insights", s.teacherListInsights)
	teacher.GET("/insights/:id", s.teacherInsightDetail)
	teacher.POST("/insights/:id/verdict", s.teacherInsightVerdict)
	teacher.GET("/revision-plans", s.teacherListRevisionPlans)
	teacher.POST("/revision-plans", s.teacherCreateRevisionPlan)
	teacher.PATCH("/revision-plans/:id", s.teacherUpdateRevisionPlan)
	teacher.GET("/revision-plans/:id/effect", s.teacherRevisionPlanEffect)
	teacher.GET("/revisions/:id/compare", s.teacherRevisionCompare)
	teacher.GET("/ai-drafts", s.teacherListAIDrafts)
	teacher.POST("/ai-drafts", s.teacherCreateAIDraft)
	teacher.GET("/ai-drafts/:id", s.teacherAIDraftDetail)
	teacher.PATCH("/ai-drafts/:id", s.teacherUpdateAIDraft)
	teacher.POST("/ai-drafts/:id/review", s.teacherReviewAIDraft)
	teacher.GET("/ai-drafts/:id/effect", s.teacherAIDraftEffect)
	teacher.GET("/ai-drafts/:id/export", s.teacherExportAIDraft)
	teacher.GET("/discussions", s.teacherDiscussions)
	teacher.POST("/discussions/:id/replies", s.teacherReplyDiscussion)
	teacher.POST("/courses/:code/requests", s.teacherCreateContentRequest)
	teacher.GET("/courses/:code/stats", s.teacherCourseStats)
	teacher.GET("/requests", s.teacherListContentRequests)
	teacher.GET("/grade", s.teacherGradeList)
	teacher.GET("/grade/:resultID", s.teacherGradeDetail)
	teacher.POST("/grade/:resultID/questions/:questionID", s.teacherGradeSubmit)
	teacher.POST("/grade/:resultID/questions/:questionID/ai-suggest", s.teacherAIGradeSuggest)
	v1.POST("/payment/callback", s.paymentCallback)
	v1.POST("/pay/alipay/notify", s.alipayNotify)
	v1.GET("/courses", s.listPublicCourses)
	v1.GET("/courses/:courseCode/cover", s.publicCoverImage)
	v1.GET("/course-covers/:code/preview", s.previewCoverImage)
	v1.GET("/courses/:courseCode", s.publicCourseDetail)
	v1.GET("/courses/:courseCode/lectures", s.listCourseLectures)
	v1.GET("/courses/:courseCode/lectures/:no/resources", authRequired(s.identity), s.listLectureResources)
	v1.GET("/courses/:courseCode/lectures/:no/practice", authRequired(s.identity), s.listLecturePractice)
	v1.POST("/courses/:courseCode/lectures/:no/practice/:questionID/answers", authRequired(s.identity), s.submitLectureAnswer)
	v1.GET("/courses/:courseCode/comments", s.listCourseComments)
	v1.POST("/courses/:courseCode/comments", authRequired(s.identity), s.createCourseComment)
	v1.POST("/courses/:courseCode/comments/:id/report", authRequired(s.identity), s.reportCourseComment)
	v1.GET("/courses/:courseCode/favorite", authRequired(s.identity), s.favoriteStatus)
	v1.POST("/courses/:courseCode/favorite", authRequired(s.identity), s.addFavorite)
	v1.DELETE("/courses/:courseCode/favorite", authRequired(s.identity), s.removeFavorite)
	v1.GET("/courses/:courseCode/lectures/:no/topics", s.listLectureTopics)
	v1.POST("/courses/:courseCode/lectures/:no/topics", authRequired(s.identity), s.createLectureTopic)
	v1.GET("/courses/:courseCode/lectures/:no/topics/:topicID/replies", s.listLectureReplies)
	v1.POST("/courses/:courseCode/lectures/:no/topics/:topicID/replies", authRequired(s.identity), s.createLectureReply)
	v1.POST("/courses/:courseCode/lectures/:no/topics/:topicID/like", authRequired(s.identity), s.likeLectureTopic)
	v1.DELETE("/courses/:courseCode/lectures/:no/topics/:topicID/like", authRequired(s.identity), s.unlikeLectureTopic)
	v1.GET("/assets/raw", authRequired(s.identity), s.downloadAsset)
	v1.GET("/assets/media", s.streamSignedMedia)
	v1.GET("/assets/inline/:student/:asset/:expires/:sig/*relative", s.streamInlineAsset)
	v1.GET("/majors", s.listMajors)
	v1.GET("/health", s.health)
	v1.GET("/verify/:certNo", s.ipRateLimit(20, time.Minute), s.verifyCert)

	// 对外公开状态（PRD v2 §7.12 K-2）：只读、聚合、**不含任何个人信息**。
	// 未启用时路由不注册，避免"存在但不可用"的暧昧状态。
	if s.cfg.PublicStatusEnabled {
		v1.GET("/public/status", s.publicStatus)
		v1.GET("/public/overview", s.publicOverview)
		v1.GET("/public/job-map", s.publicJobMap)
		v1.GET("/public/showcase", s.publicShowcase)
		v1.GET("/me/showcase", authRequired(s.identity), s.myShowcase)
		v1.POST("/me/showcase", authRequired(s.identity), s.createShowcase)
		v1.POST("/me/showcase/:id/revoke", authRequired(s.identity), s.revokeShowcase)
		v1.GET("/public/operations", s.publicOperations)
	}
	return r
}

// health 健康检查。部署流水线的探活依赖（见 deploy/README.md）。
func (s *Server) health(c *gin.Context) {
	if s.database != nil {
		if err := s.database.Ping(c.Request.Context()); err != nil {
			c.JSON(http.StatusServiceUnavailable, envelope{Code: 10902, Msg: "数据库不可用"})
			return
		}
	}
	c.JSON(http.StatusOK, envelope{Code: 0, Data: gin.H{
		"status":     "ok",
		"version":    Version,
		"uptimeSec":  int64(time.Since(StartedAt).Seconds()),
		"observedAt": clock.From(c.Request.Context()).Now().Format(time.RFC3339),
	}})
}

// publicStatus 供 CCIT 官网 / AOC 读取的平台可用性快照。
//
// 硬约束（PRD v2 §7.12 K-2）：
//   - **不得**返回任何姓名、身份证号（含脱敏）、手机号、订单金额明细；
//   - 不可用时必须如实返回 unavailable，**不得伪造健康**。
//
// 具体聚合见 publicStatusSnapshot（public_status.go）：未接数据源时返回 null 而非 0
// —— 0 会被误读为"真的没有课程"，属铁律二禁止的编数；null 表达"未知"。
func (s *Server) publicStatus(c *gin.Context) {
	c.JSON(http.StatusOK, envelope{Code: 0, Data: s.publicStatusSnapshot(c.Request.Context())})
}

// 状态取值（与 PRD v2 §7.12 K-2 一致）。
const (
	statusAvailable   = "available"
	statusDegraded    = "degraded"
	statusUnavailable = "unavailable"
)

// accessLog 记录访问日志，并对 URL 做敏感信息过滤。
//
// 为什么必须过滤路径：即便登录/注册走 POST body（PRD v2 §9.2 的硬要求），
// 只要有人在别处把身份证号拼进 query，日志就会留下明文。
// 这里做**最后一道兜底**，配合 deploy/scripts/scan-sensitive.sh 的静态扫描形成双层防护。
func (s *Server) accessLog() gin.HandlerFunc {
	logger := slog.Default()
	return func(c *gin.Context) {
		start := time.Now()
		appendMiddlewareTrace(c, "access_log")
		c.Next()

		raw := c.Request.URL.RequestURI()
		if s.cfg.LogRedactEnabled {
			raw = redact.String(raw)
		}
		logger.Info("http",
			"method", c.Request.Method,
			"uri", raw,
			"status", c.Writer.Status(),
			"costMs", time.Since(start).Milliseconds(),
		)
	}
}

// acquireAILock 限制同一学员同时 1 路 AI 请求（PRD §1.8 / §7.5）。
func (s *Server) acquireAILock(studentID int64) (func(), bool) {
	if s == nil || studentID <= 0 {
		return func() {}, false
	}
	value, _ := s.aiLocks.LoadOrStore(studentID, make(chan struct{}, 1))
	ch := value.(chan struct{})
	select {
	case ch <- struct{}{}:
		return func() { <-ch }, true
	default:
		return func() {}, false
	}
}
