// Package httpapi expõe a API REST do Server: autenticação, usuários, agentes e identidade visual.
package httpapi

import (
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/AprendendoLinux/corujabackup/internal/agentsrv"
	"github.com/AprendendoLinux/corujabackup/internal/cloud"
	"github.com/AprendendoLinux/corujabackup/internal/cloudmgr"
	"github.com/AprendendoLinux/corujabackup/internal/federation"
	"github.com/AprendendoLinux/corujabackup/internal/netdest"
	"github.com/AprendendoLinux/corujabackup/internal/pb"
	"github.com/AprendendoLinux/corujabackup/internal/ratelimit"
	"github.com/AprendendoLinux/corujabackup/internal/secrets"
	"github.com/AprendendoLinux/corujabackup/internal/store"
	"github.com/AprendendoLinux/corujabackup/internal/version"
)

type Pinger interface {
	PingContext(ctx context.Context) error
}

// AgentHub é o que a API precisa do serviço gRPC (quem está online; derrubar um agente revogado).
type AgentHub interface {
	Online() map[int64]time.Time
	Revoke(id int64, reason string)
	PushJobs(ctx context.Context, agentID int64)
	RunNow(agentID, jobID int64, runUID, mode string) error // mode: "", "full" ou "incremental"
	CancelRun(agentID int64, runUID string, keep bool) error
	Call(ctx context.Context, agentID int64, kind string, payload []byte, timeout time.Duration) ([]byte, error)
	Action(agentID int64, act *pb.AgentAction) error
	FetchDownload(ctx context.Context, agentID int64, act *pb.AgentAction, wait time.Duration) (io.ReadCloser, string, error)
	Links() map[string]agentsrv.LinkState
	Wake()
	// SourceSpec: a definição do job (de outro agente) para o agente target restaurar a execução runUID (0.0.65).
	SourceSpec(ctx context.Context, j store.Job, target int64, runUID string) *pb.JobSpec
	// WatchMikrotikKey: a restauração uid aplica o backup no roteador do job; se a chave SSH mudar, o job é atualizado.
	WatchMikrotikKey(uid string, jobID int64)
}

// CloudAdmin é o que a API precisa do gerenciador de contas de nuvem (cloudmgr.Manager).
type CloudAdmin interface {
	Create(ctx context.Context, name, typ string, cfg cloudmgr.AccountConfig) (int64, *cloud.Device, error)
	Reauthorize(ctx context.Context, id int64) (*cloud.Device, error)
	PollDevice(ctx context.Context, id int64) (string, *cloud.Device, error)
	Test(ctx context.Context, id int64) (string, cloud.Quota, error)
	Invalidate(id int64)
	BeginWeb(ctx context.Context, name, typ, origin string) (loginURL, state string, err error)
	BeginWebReauth(ctx context.Context, id int64, origin string) (loginURL, state string, err error)
	UsesPopup(ctx context.Context, id int64) bool
	CreateDestination(ctx context.Context, name string, equip netdest.Config, accessLabel string, acc netdest.Access) (id, accessID int64, err error)
	DestConfig(ctx context.Context, id int64) (*netdest.Config, error)
	// storage de rede como equipamento + acessos (0.0.39)
	Compose(ctx context.Context, accountID, accessID int64, loc netdest.Location) (*netdest.Config, error)
	JobDest(ctx context.Context, j store.Job) (*netdest.Config, error)
	AddAccess(ctx context.Context, accountID int64, label string, acc netdest.Access) (int64, error)
	UpdateAccess(ctx context.Context, accessID int64, label string, acc *netdest.Access) error
	MergedAccess(ctx context.Context, accessID int64, acc netdest.Access) (netdest.Access, error)
	DeleteAccess(ctx context.Context, accessID int64) error
	FinishWeb(ctx context.Context, state, code string) (int64, error)
	Open(ctx context.Context, accountID int64, folder, name string) (io.ReadCloser, int64, error)
	Folders(ctx context.Context, accountID int64, parent string) ([]string, error)
	Files(ctx context.Context, accountID int64, folder string) ([]string, error)
}

type Server struct {
	DB          *sql.DB
	Store       *store.Store
	Pinger      Pinger
	Agents      AgentHub
	Clouds      CloudAdmin
	Box         *secrets.Box
	Dir         Directory          // acesso ao Active Directory (nil = LDAP de verdade)
	Msg         Messenger          // envio imediato de e-mail/Telegram (nil = de verdade)
	FedClient   *federation.Client // login federado (nil = cliente padrão)
	Notifier    NotifyAdmin
	Started     time.Time
	Web         http.Handler
	Fingerprint string // impressão digital do certificado do canal dos agentes
	TrustProxy  bool
	SetupCode   string // código de uma execução, mostrado nos logs, exigido na configuração inicial

	LoginLimiter *ratelimit.Limiter
	pol          policyCache
	fed          fedState
	sseTotal     atomic.Int32
	sseUser      sync.Map
	now          func() time.Time
}

func (s *Server) clock() time.Time {
	if s.now != nil {
		return s.now()
	}
	return time.Now()
}

func (s *Server) Routes() http.Handler {
	if s.LoginLimiter == nil {
		s.LoginLimiter = ratelimit.New(5, 15*time.Minute)
	}
	mux := http.NewServeMux()
	// públicas
	mux.HandleFunc("GET /api/health", s.health)
	mux.HandleFunc("GET /api/version", s.version)
	mux.HandleFunc("GET /api/branding", s.branding)
	mux.HandleFunc("GET /api/branding/logo", s.logo)
	mux.HandleFunc("PUT /api/branding", s.authed(roleAdmin, s.saveBranding))
	mux.HandleFunc("POST /api/branding/logo", s.authed(roleAdmin, s.uploadLogo))
	mux.HandleFunc("GET /api/branding/themes/{id}/logo", s.themeLogo)
	mux.HandleFunc("POST /api/branding/themes/import", s.authed(roleAdmin, s.importTheme))
	mux.HandleFunc("DELETE /api/branding/logo", s.authed(roleAdmin, s.deleteLogo))
	mux.HandleFunc("GET /api/setup/status", s.setupStatus)
	mux.HandleFunc("POST /api/setup", s.setup)
	mux.HandleFunc("POST /api/login", s.login)
	mux.HandleFunc("POST /api/login/2fa", s.login2FA)
	mux.HandleFunc("POST /api/login/2fa/resend", s.resend2FA)
	mux.HandleFunc("GET /api/login/providers", s.loginProviders)
	mux.HandleFunc("GET /auth/oidc/{id}/start", s.fedStart)
	mux.HandleFunc("GET "+fedCallbackPath, s.fedCallback)
	mux.HandleFunc("GET /api/fed", s.authed(roleAdmin, s.getFed))
	mux.HandleFunc("POST /api/fed/providers", s.authed(roleAdmin, s.saveFed))
	mux.HandleFunc("PUT /api/fed/providers/{id}", s.authed(roleAdmin, s.saveFed))
	mux.HandleFunc("DELETE /api/fed/providers/{id}", s.authed(roleAdmin, s.deleteFed))
	mux.HandleFunc("POST /api/fed/test", s.authed(roleAdmin, s.testFed))
	mux.HandleFunc("GET /api/fed/test-result/{token}", s.authed(roleAdmin, s.fedTestResult))
	mux.HandleFunc("POST /api/fed/providers/{id}/test-login", s.authed(roleAdmin, s.testFedPassword))
	mux.HandleFunc("GET /api/fed/providers/{id}/mappings", s.authed(roleAdmin, s.listFedMappings))
	mux.HandleFunc("POST /api/fed/providers/{id}/mappings", s.authed(roleAdmin, s.addFedMapping))
	mux.HandleFunc("PATCH /api/fed/providers/{id}/mappings/{mid}", s.authed(roleAdmin, s.patchFedMapping))
	mux.HandleFunc("DELETE /api/fed/providers/{id}/mappings/{mid}", s.authed(roleAdmin, s.deleteFedMapping))
	mux.HandleFunc("POST /api/logout", s.logout)
	// autenticadas
	mux.HandleFunc("GET /api/me", s.authed(roleAny, s.me))
	mux.HandleFunc("PATCH /api/me", s.authed(roleAny, s.updateMe))
	mux.HandleFunc("POST /api/me/password", s.authed(roleAny, s.changePassword))
	mux.HandleFunc("POST /api/me/avatar", s.authed(roleAny, s.uploadAvatar))
	mux.HandleFunc("DELETE /api/me/avatar", s.authed(roleAny, s.deleteAvatar))
	mux.HandleFunc("GET /api/users/{id}/avatar", s.authed(roleAny, s.avatar))
	mux.HandleFunc("POST /api/me/2fa/begin", s.authed(roleAny, s.twoFABegin))
	mux.HandleFunc("POST /api/me/2fa/enable", s.authed(roleAny, s.twoFAEnable))
	mux.HandleFunc("POST /api/me/2fa/disable", s.authed(roleAny, s.twoFADisable))
	mux.HandleFunc("GET /api/me/2fa/options", s.authed(roleAny, s.mfaOptions))
	mux.HandleFunc("PUT /api/me/email", s.authed(roleAny, s.setMyEmail))
	mux.HandleFunc("POST /api/me/2fa/email/code", s.authed(roleAny, s.emailCodeSend))
	mux.HandleFunc("POST /api/me/2fa/email/enable", s.authed(roleAny, s.emailMFAEnable))
	mux.HandleFunc("GET /api/system", s.authed(roleAny, s.system))
	mux.HandleFunc("GET /api/users", s.authed(roleAdmin, s.listUsers))
	mux.HandleFunc("POST /api/users", s.authed(roleAdmin, s.createUser))
	mux.HandleFunc("PATCH /api/users/{id}", s.authed(roleAdmin, s.updateUser))
	mux.HandleFunc("DELETE /api/users/{id}", s.authed(roleAdmin, s.deleteUser))
	mux.HandleFunc("GET /api/audit", s.authed(roleAdmin, s.audit))
	mux.HandleFunc("GET /api/audit.csv", s.authed(roleAdmin, s.auditCSV))
	mux.HandleFunc("GET /api/security", s.authed(roleAdmin, s.getSecurity))
	mux.HandleFunc("PUT /api/security", s.authed(roleAdmin, s.saveSecurity))
	mux.HandleFunc("POST /api/security/metrics-token", s.authed(roleAdmin, s.newMetricsToken))
	mux.HandleFunc("DELETE /api/security/metrics-token", s.authed(roleAdmin, s.deleteMetricsToken))
	mux.HandleFunc("GET /metrics", s.metrics)
	mux.HandleFunc("GET /api/me/sessions", s.authed(roleAny, s.mySessions))
	mux.HandleFunc("GET /api/me/trusted-devices", s.authed(roleAny, s.myTrustedDevices))
	mux.HandleFunc("DELETE /api/me/trusted-devices", s.authed(roleAny, s.forgetTrustedDevices))
	mux.HandleFunc("DELETE /api/me/sessions/{id}", s.authed(roleAny, s.revokeSession))
	mux.HandleFunc("POST /api/me/sessions/revoke-others", s.authed(roleAny, s.revokeOtherSessions))
	mux.HandleFunc("GET /api/agents", s.authed(roleAny, s.listAgents))
	mux.HandleFunc("GET /api/teams", s.authed(roleAny, s.listTeams))
	mux.HandleFunc("POST /api/teams", s.authed(roleAdmin, s.createTeam))
	mux.HandleFunc("PUT /api/teams/{id}", s.authed(roleAdmin, s.updateTeam))
	mux.HandleFunc("DELETE /api/teams/{id}", s.authed(roleAdmin, s.deleteTeam))
	mux.HandleFunc("PUT /api/users/{id}/teams", s.authed(roleAdmin, s.setUserTeams))
	mux.HandleFunc("PUT /api/agents/{id}/team", s.authed(roleAdmin, s.setAgentTeam))
	mux.HandleFunc("POST /api/agents/tokens", s.authed(roleOperator, s.createToken))
	mux.HandleFunc("DELETE /api/agents/tokens/{id}", s.authed(roleOperator, s.guard(resToken, s.deleteToken)))
	mux.HandleFunc("PATCH /api/agents/{id}", s.authed(roleOperator, s.guard(resAgent, s.renameAgent)))
	mux.HandleFunc("POST /api/agents/{id}/revoke", s.authed(roleOperator, s.guard(resAgent, s.revokeAgent)))
	mux.HandleFunc("DELETE /api/agents/{id}", s.authed(roleOperator, s.guard(resAgent, s.deleteAgent)))
	mux.HandleFunc("GET /api/agents/{id}/containers", s.authed(roleOperator, s.guard(resAgent, s.agentContainers)))
	mux.HandleFunc("GET /api/agents/{id}/browse", s.authed(roleOperator, s.guard(resAgent, s.agentBrowse)))
	mux.HandleFunc("GET /api/agents/{id}/size", s.authed(roleOperator, s.guard(resAgent, s.agentDirSize)))
	mux.HandleFunc("POST /api/agents/{id}/db-test", s.authed(roleOperator, s.guard(resAgent, s.dbTest)))
	mux.HandleFunc("POST /api/agents/{id}/mikrotik-test", s.authed(roleOperator, s.guard(resAgent, s.mikrotikTest)))
	mux.HandleFunc("GET /api/notifications/channels", s.authed(roleOperator, s.listChannels))
	mux.HandleFunc("POST /api/notifications/channels", s.authed(roleOperator, s.createChannel))
	mux.HandleFunc("PATCH /api/notifications/channels/{id}", s.authed(roleOperator, s.guard(resChannel, s.updateChannel)))
	mux.HandleFunc("DELETE /api/notifications/channels/{id}", s.authed(roleOperator, s.guard(resChannel, s.deleteChannel)))
	mux.HandleFunc("POST /api/notifications/channels/{id}/test", s.authed(roleOperator, s.guard(resChannel, s.testChannel)))
	mux.HandleFunc("GET /api/notifications/rules", s.authed(roleAdmin, s.listRules))
	mux.HandleFunc("POST /api/notifications/rules", s.authed(roleAdmin, s.createRule))
	mux.HandleFunc("PATCH /api/notifications/rules/{id}", s.authed(roleAdmin, s.updateRule))
	mux.HandleFunc("DELETE /api/notifications/rules/{id}", s.authed(roleAdmin, s.deleteRule))
	mux.HandleFunc("POST /api/notifications/rules/{id}/send-now", s.authed(roleAdmin, s.sendRuleNow))
	mux.HandleFunc("GET /api/notifications/log", s.authed(roleOperator, s.notifyLog))
	mux.HandleFunc("GET /api/notify/senders", s.authed(roleOperator, s.getSenders))
	mux.HandleFunc("PUT /api/notify/senders/mail", s.authed(roleAdmin, s.saveMailSender))
	mux.HandleFunc("POST /api/notify/senders/mail/test", s.authed(roleOperator, s.testMailSender))
	mux.HandleFunc("DELETE /api/notify/senders/mail", s.authed(roleAdmin, s.deleteMailSender))
	mux.HandleFunc("PUT /api/notify/senders/telegram", s.authed(roleAdmin, s.saveBot))
	mux.HandleFunc("POST /api/notify/senders/telegram/test", s.authed(roleOperator, s.testBot))
	mux.HandleFunc("DELETE /api/notify/senders/telegram", s.authed(roleAdmin, s.deleteBot))
	// 0.0.83: vários remetentes (as rotas acima continuam valendo para o padrão)
	mux.HandleFunc("POST /api/notify/senders/mail/new", s.authed(roleOperator, s.createMail))
	mux.HandleFunc("PUT /api/notify/senders/mail/{id}", s.authed(roleOperator, s.guard(resSender, s.updateMail)))
	mux.HandleFunc("POST /api/notify/senders/mail/{id}/default", s.authed(roleOperator, s.guard(resSender, s.defaultMail)))
	mux.HandleFunc("DELETE /api/notify/senders/mail/{id}", s.authed(roleOperator, s.guard(resSender, s.deleteMailID)))
	mux.HandleFunc("POST /api/notify/senders/telegram/new", s.authed(roleOperator, s.createBotSender))
	mux.HandleFunc("PUT /api/notify/senders/telegram/{id}", s.authed(roleOperator, s.guard(resSender, s.updateBotSender)))
	mux.HandleFunc("POST /api/notify/senders/telegram/{id}/default", s.authed(roleOperator, s.guard(resSender, s.defaultBot)))
	mux.HandleFunc("DELETE /api/notify/senders/telegram/{id}", s.authed(roleOperator, s.guard(resSender, s.deleteBotID)))
	mux.HandleFunc("GET /api/notify/strategy", s.authed(roleOperator, s.getStrategy))
	mux.HandleFunc("PUT /api/notify/strategy", s.authed(roleOperator, s.saveStrategy))
	mux.HandleFunc("POST /api/notify/strategy/send-now", s.authed(roleOperator, s.sendSummaryNow))
	mux.HandleFunc("GET /api/agents/notify", s.authed(roleOperator, s.listAgentNotify))
	mux.HandleFunc("PUT /api/agents/{id}/notify", s.authed(roleOperator, s.guard(resAgent, s.setAgentNotify)))
	mux.HandleFunc("PUT /api/notifications/channels/{id}/agents", s.authed(roleOperator, s.guard(resChannel, s.putChannelAgents)))
	mux.HandleFunc("PUT /api/jobs/{id}/owners", s.authed(roleOperator, s.guard(resJob, s.setRouterNotify)))
	mux.HandleFunc("PUT /api/agents/{id}/offline-alert", s.authed(roleOperator, s.guard(resAgent, s.setAgentOfflineAlert)))
	mux.HandleFunc("POST /api/agents/{id}/pause", s.authed(roleOperator, s.guard(resAgent, s.pauseAgent)))
	mux.HandleFunc("POST /api/agents/{id}/resume", s.authed(roleOperator, s.guard(resAgent, s.resumeAgent)))
	mux.HandleFunc("GET /api/jobs/{id}/notify", s.authed(roleOperator, s.guard(resJob, s.getJobNotify)))
	mux.HandleFunc("PUT /api/jobs/{id}/notify", s.authed(roleOperator, s.guard(resJob, s.setJobNotify)))
	mux.HandleFunc("GET /api/ad/config", s.authed(roleAdmin, s.getADConfig))
	mux.HandleFunc("PUT /api/ad/config", s.authed(roleAdmin, s.saveADConfig))
	mux.HandleFunc("POST /api/ad/test", s.authed(roleAdmin, s.testAD))
	mux.HandleFunc("GET /api/ad/tree", s.authed(roleAdmin, s.adTree))
	mux.HandleFunc("GET /api/ad/search", s.authed(roleAdmin, s.adSearch))
	mux.HandleFunc("GET /api/ad/mappings", s.authed(roleAdmin, s.listADMappings))
	mux.HandleFunc("POST /api/ad/mappings", s.authed(roleAdmin, s.addADMapping))
	mux.HandleFunc("PATCH /api/ad/mappings/{id}", s.authed(roleAdmin, s.updateADMapping))
	mux.HandleFunc("DELETE /api/ad/mappings/{id}", s.authed(roleAdmin, s.deleteADMapping))
	mux.HandleFunc("POST /api/ad/check", s.authed(roleAdmin, s.checkADUser))
	mux.HandleFunc("GET /api/system/settings", s.authed(roleAdmin, s.getSystem))
	mux.HandleFunc("PUT /api/system/settings", s.authed(roleAdmin, s.saveSystem))
	mux.HandleFunc("POST /api/system/oauth-broker/test", s.authed(roleAdmin, s.testBroker))
	mux.HandleFunc("GET /api/notifications/settings", s.authed(roleAdmin, s.getNotifySettings))
	mux.HandleFunc("PUT /api/notifications/settings", s.authed(roleAdmin, s.saveNotifySettings))
	mux.HandleFunc("GET /api/reports/daily.pdf", s.authed(roleOperator, s.dailyPDF))
	mux.HandleFunc("GET /api/clouds", s.authed(roleAny, s.listClouds))
	mux.HandleFunc("POST /api/clouds", s.authed(roleOperator, s.createCloud))
	mux.HandleFunc("POST /api/destinations/test", s.authed(roleOperator, s.testDestination))
	mux.HandleFunc("POST /api/destinations", s.authed(roleOperator, s.createDestination))
	mux.HandleFunc("POST /api/destinations/browse", s.authed(roleOperator, s.browseDestination))
	mux.HandleFunc("GET /api/destinations/{id}/accesses", s.authed(roleOperator, s.guard(resCloud, s.listAccesses)))
	mux.HandleFunc("POST /api/destinations/{id}/space", s.authed(roleOperator, s.guard(resCloud, s.spaceNow)))
	mux.HandleFunc("POST /api/destinations/{id}/accesses", s.authed(roleOperator, s.guard(resCloud, s.createAccess)))
	mux.HandleFunc("PUT /api/destinations/{id}/accesses/{aid}", s.authed(roleOperator, s.guard(resCloud, s.updateAccess)))
	mux.HandleFunc("DELETE /api/destinations/{id}/accesses/{aid}", s.authed(roleOperator, s.guard(resCloud, s.deleteAccess)))
	mux.HandleFunc("GET /api/clouds/{id}/shares", s.authed(roleOperator, s.guard(resCloud, s.destShares)))
	mux.HandleFunc("POST /api/clouds/{id}/write-test", s.authed(roleOperator, s.guard(resCloud, s.destWriteTest)))
	mux.HandleFunc("POST /api/runs/{id}/fetch", s.authed(roleOperator, s.guard(resRun, s.fetchRun)))
	mux.HandleFunc("GET /api/runs/{id}/browse", s.authed(roleOperator, s.guard(resRun, s.browseRun)))
	mux.HandleFunc("POST /api/runs/{id}/index", s.authed(roleOperator, s.guard(resRun, s.indexRun)))
	mux.HandleFunc("GET /api/runs/{id}/index", s.authed(roleOperator, s.guard(resRun, s.indexStatus)))
	mux.HandleFunc("POST /api/runs/{id}/restore", s.authed(roleOperator, s.guard(resRun, s.restoreRun)))
	mux.HandleFunc("GET /api/jobs/{id}/versions", s.authed(roleOperator, s.guard(resJob, s.jobVersions)))
	mux.HandleFunc("GET /api/jobs/{id}/presence", s.authed(roleOperator, s.guard(resJob, s.jobPresence)))
	mux.HandleFunc("POST /api/runs/{id}/download", s.authed(roleOperator, s.guard(resRun, s.prepareDownload)))
	mux.HandleFunc("GET /api/runs/{id}/databases", s.authed(roleOperator, s.guard(resRun, s.runDatabases)))
	mux.HandleFunc("POST /api/runs/{id}/restore-db", s.authed(roleOperator, s.guard(resRun, s.restoreDatabases)))
	mux.HandleFunc("GET /api/downloads/{token}", s.authed(roleOperator, s.serveDownload))
	mux.HandleFunc("GET /api/runs/{id}/members", s.authed(roleOperator, s.guard(resRun, s.runMembers)))
	mux.HandleFunc("POST /api/runs/{id}/restore-mikrotik", s.authed(roleAdmin, s.restoreMikrotik))
	mux.HandleFunc("GET /api/restores", s.authed(roleAny, s.listRestores))
	mux.HandleFunc("GET /api/restores/{id}", s.authed(roleAny, s.guard(resRestore, s.getRestore)))
	mux.HandleFunc("POST /api/restores/{id}/cancel", s.authed(roleOperator, s.guard(resRestore, s.cancelRestore)))
	mux.HandleFunc("POST /api/clouds/oauth/begin", s.authed(roleOperator, s.beginCloudWeb))
	mux.HandleFunc("POST /api/clouds/oauth/finish", s.authed(roleOperator, s.finishCloudWeb))
	mux.HandleFunc("GET /api/clouds/{id}/folders", s.authed(roleOperator, s.guard(resCloud, s.destFolders)))
	mux.HandleFunc("POST /api/clouds/{id}/poll", s.authed(roleOperator, s.guard(resCloud, s.pollCloud)))
	mux.HandleFunc("POST /api/clouds/{id}/reauthorize", s.authed(roleOperator, s.guard(resCloud, s.reauthCloud)))
	mux.HandleFunc("POST /api/clouds/{id}/test", s.authed(roleOperator, s.guard(resCloud, s.testCloud)))
	mux.HandleFunc("DELETE /api/clouds/{id}", s.authed(roleOperator, s.guard(resCloud, s.deleteCloud)))
	mux.HandleFunc("PUT /api/clouds/{id}/team", s.authed(roleAdmin, s.setCloudTeam))
	mux.HandleFunc("GET /api/jobs", s.authed(roleAny, s.listJobs))
	mux.HandleFunc("POST /api/jobs", s.authed(roleOperator, s.createJob))
	mux.HandleFunc("PATCH /api/jobs/{id}", s.authed(roleOperator, s.guard(resJob, s.updateJob)))
	mux.HandleFunc("DELETE /api/jobs/{id}", s.authed(roleOperator, s.guard(resJob, s.deleteJob)))
	mux.HandleFunc("POST /api/jobs/{id}/run", s.authed(roleOperator, s.guard(resJob, s.runJobNow)))
	mux.HandleFunc("GET /api/runs", s.authed(roleAny, s.listRuns))
	mux.HandleFunc("GET /api/runs/{id}", s.authed(roleAny, s.guard(resRun, s.getRun)))
	mux.HandleFunc("GET /api/runs/{id}/stream", s.authed(roleAny, s.guard(resRun, s.streamRun)))
	mux.HandleFunc("POST /api/runs/{id}/cancel", s.authed(roleOperator, s.guard(resRun, s.cancelRun)))
	mux.HandleFunc("GET /api/runs/{id}/download", s.authed(roleOperator, s.guard(resRun, s.downloadRun)))
	mux.HandleFunc("POST /api/runs/{id}/reupload", s.authed(roleOperator, s.guard(resRun, s.reuploadRun)))
	mux.HandleFunc("POST /api/runs/{id}/extract", s.authed(roleOperator, s.guard(resRun, s.extractRun)))
	mux.HandleFunc("GET /api/stats", s.authed(roleAny, s.stats))
	mux.HandleFunc("GET /api/dashboard", s.authed(roleAny, s.dashboard))
	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 404, map[string]string{"error": "rota inexistente"})
	})
	if s.Web != nil {
		mux.Handle("/", s.Web)
	}
	return s.secure(mux)
}

// secure: cabeçalhos de segurança + proteção CSRF (Origin igual ao Host e cabeçalho customizado nas escritas).
func (s *Server) secure(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "same-origin")
		h.Set("Content-Security-Policy", "default-src 'self'; img-src 'self' data:; style-src 'self' 'unsafe-inline'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'")
		h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=(), payment=(), usb=()")
		// same-origin-allow-popups (0.0.64): isola o Coruja de quem o abrir, mas mantém o vínculo com a janela de login que ele
		// abre (Google, OneDrive, Dropbox). Com "same-origin" o navegador cortava esse vínculo ao sair para o provedor e a
		// página de retorno não conseguia devolver o código ("Esta janela deve ser aberta pelo Coruja").
		h.Set("Cross-Origin-Opener-Policy", "same-origin-allow-popups")
		h.Set("Cross-Origin-Resource-Policy", "same-origin")
		if s.isHTTPS(r) {
			h.Set("Strict-Transport-Security", "max-age=15552000")
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead && r.Method != http.MethodOptions {
			if o := r.Header.Get("Origin"); o != "" {
				if u, err := url.Parse(o); err != nil || u.Host != r.Host {
					writeJSON(w, 403, map[string]string{"error": "origem não permitida"})
					return
				}
			}
			if strings.HasPrefix(r.URL.Path, "/api/") && r.Header.Get("X-Coruja-CSRF") != "1" {
				writeJSON(w, 403, map[string]string{"error": "requisição recusada (CSRF)"})
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) clientIP(r *http.Request) string {
	if s.TrustProxy {
		// O proxy confiável ACRESCENTA o endereço de quem o contatou ao fim da lista; os da esquerda podem ter sido forjados pelo
		// cliente. Vale, portanto, o último.
		if xf := r.Header.Get("X-Forwarded-For"); xf != "" {
			parts := strings.Split(xf, ",")
			if ip := strings.TrimSpace(parts[len(parts)-1]); net.ParseIP(ip) != nil {
				return ip
			}
		}
	}
	h, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return h
}

func (s *Server) isHTTPS(r *http.Request) bool {
	return r.TLS != nil || (s.TrustProxy && strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https"))
}

func (s *Server) health(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	status, code, dbOK := "ok", 200, true
	if s.Pinger != nil {
		if err := s.Pinger.PingContext(ctx); err != nil {
			status, code, dbOK = "degraded", 503, false
		}
	}
	writeJSON(w, code, map[string]any{"status": status, "database": dbOK, "version": version.Version,
		"uptime_seconds": int(time.Since(s.Started).Seconds())})
}

func (s *Server) version(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, 200, map[string]string{"name": version.Name, "version": version.Version})
}

func (s *Server) system(w http.ResponseWriter, r *http.Request, _ *ctxUser) {
	writeJSON(w, 200, map[string]any{"version": version.Version, "fingerprint": s.Fingerprint})
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]string{"error": msg})
}

func decode(w http.ResponseWriter, r *http.Request, dst any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		writeErr(w, 400, "requisição inválida")
		return false
	}
	return true
}

// Housekeeping faz a limpeza periódica de memória (limitadores de tentativas).
func (s *Server) Housekeeping() {
	if s.LoginLimiter != nil {
		s.LoginLimiter.Sweep()
	}
}
