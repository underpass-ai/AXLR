package service

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/underpass-ai/AXLR/tui/adapters/storage"
	"github.com/underpass-ai/AXLR/tui/application"
	"github.com/underpass-ai/AXLR/tui/domain"
	"google.golang.org/grpc"
)

type Dependencies struct {
	Start      application.StartTurnUseCase
	Resolve    application.ResolveToolUseCase
	Catalog    application.ToolCatalogPort
	Tools      application.ToolExecutionPort
	Approval   application.ToolApprovalPolicyPort
	Validation application.ToolArgumentValidationPort
	Ready      func(context.Context) error
	// ProbeSandbox checks that an execution's sandbox can confine a
	// command on this host; CreateSession refuses a sandbox it fails, and
	// every sandbox when it is nil.
	ProbeSandbox func(context.Context, domain.ExecutionSandbox) (string, error)
	// Routing is the settings' default routing, which a session created
	// without one takes; nil leaves such a session on its model.
	Routing *domain.ExecutionRouting
	// Skills are the installed catalog skills CreateSession resolves an
	// execution's pins against; nil refuses every pin.
	Skills application.InstalledSkillsPort
	// Sessions is the store the loop was composed with (OpenSessions); nil
	// opens one under the state directory.
	Sessions *Sessions
	// Lifecycle runs each session's MADE instance and memory recall, as
	// the console does (decision D4); nil records nothing. CloseSession and
	// shutdown close the instances it opened.
	Lifecycle *application.SessionCeremony
	// Labels keeps the sessions' titles, which the loop derives and
	// SetSessionTitle replaces; nil opens the store under the state
	// directory.
	Labels application.SessionLabelsPort
	// Sandbox is what local commands run under, which Readiness reports.
	Sandbox SandboxState
	// ForgedTools are the workspace's forged tools and the catalogs they
	// install from; the zero value has them off.
	ForgedTools application.CatalogUseCase
	// Servers lists the registered MCP servers for ListServers.
	Servers ServerListPort
	// Log takes one line about what the service could not do and no client
	// is told, such as an event it could not journal; nil writes it to the
	// standard logger.
	Log func(string)
}

type Server struct {
	Config         Config
	deps           Dependencies
	base           *storage.SessionStore
	sessions       *sessionStore
	events         *eventStore
	keys           *idempotencyStore
	calls          *callStore
	audit          *auditStore
	principals     map[string]Principal
	mu             sync.Mutex
	jobs           sync.WaitGroup
	closing        bool
	operations     map[string]context.CancelFunc
	locks          map[string]*sync.Mutex
	callLocks      map[string]*sync.Mutex
	titles         sync.Mutex
	grants         sync.Mutex
	directSlots    chan struct{}
	streamSlots    chan struct{}
	root           context.Context
	stop           context.CancelFunc
	handlersOnce   sync.Once
	operationAPI   http.Handler
	operationProbe http.Handler
}

func NewServer(cfg Config, deps Dependencies) (*Server, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	if deps.Log == nil {
		deps.Log = func(line string) { log.Print(line) }
	}
	policy, err := loadPrincipals(cfg.PrincipalsFile)
	if err != nil {
		return nil, err
	}
	sessions := deps.Sessions
	if sessions == nil {
		if sessions, err = OpenSessions(cfg); err != nil {
			return nil, err
		}
	}
	base := sessions.base
	events, err := newEventStore(filepath.Join(cfg.StateDir, "events"))
	if err != nil {
		base.Close()
		return nil, err
	}
	keys, err := newIdempotencyStore(filepath.Join(cfg.StateDir, "idempotency"))
	if err != nil {
		base.Close()
		return nil, err
	}
	calls, err := newCallStore(filepath.Join(cfg.StateDir, "tool-calls"))
	if err != nil {
		base.Close()
		return nil, err
	}
	if err := calls.Recover(); err != nil {
		base.Close()
		return nil, err
	}
	audit, err := newAuditStore(filepath.Join(cfg.StateDir, "audit"))
	if err != nil {
		base.Close()
		return nil, err
	}
	wrapped := sessions.wrapped
	unreadable := newUnreadableJournals(deps.Log)
	if err := recoverSessions(wrapped, events, unreadable); err != nil {
		audit.Close()
		base.Close()
		return nil, err
	}
	if err := recoverClaims(keys, calls, events, unreadable); err != nil {
		audit.Close()
		base.Close()
		return nil, err
	}
	deps.Start.Store = wrapped
	deps.Start.Continue.Store = wrapped
	deps.Resolve.Store = wrapped
	deps.Resolve.Continue.Store = wrapped
	if deps.Lifecycle != nil {
		deps.Lifecycle.Store = wrapped
	}
	if deps.Labels == nil {
		if deps.Labels, err = storage.NewSessionLabelStore(filepath.Join(cfg.StateDir, "session-labels.json")); err != nil {
			audit.Close()
			base.Close()
			return nil, err
		}
	}
	root, stop := context.WithCancel(context.Background())
	return &Server{Config: cfg, deps: deps, base: base, sessions: wrapped, events: events, keys: keys, calls: calls, audit: audit, principals: policy, operations: map[string]context.CancelFunc{}, locks: map[string]*sync.Mutex{}, callLocks: map[string]*sync.Mutex{}, directSlots: make(chan struct{}, 8), streamSlots: make(chan struct{}, 64), root: root, stop: stop}, nil
}

func (s *Server) Close() error {
	s.stop()
	s.mu.Lock()
	s.closing = true
	for _, cancel := range s.operations {
		cancel()
	}
	s.mu.Unlock()
	s.jobs.Wait()
	s.closeInstances()
	return errors.Join(s.base.Close(), s.audit.Close())
}

func (s *Server) startBackground(run func()) bool {
	s.mu.Lock()
	if s.closing {
		s.mu.Unlock()
		return false
	}
	s.jobs.Add(1)
	s.mu.Unlock()
	go func() {
		defer s.jobs.Done()
		run()
	}()
	return true
}

func newID() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}

func (s *Server) sessionLock(id string) *sync.Mutex {
	s.mu.Lock()
	defer s.mu.Unlock()
	lock := s.locks[id]
	if lock == nil {
		lock = &sync.Mutex{}
		s.locks[id] = lock
	}
	return lock
}

func (s *Server) callLock(id string) *sync.Mutex {
	s.mu.Lock()
	defer s.mu.Unlock()
	lock := s.callLocks[id]
	if lock == nil {
		lock = &sync.Mutex{}
		s.callLocks[id] = lock
	}
	return lock
}

func (s *Server) registerOperation(id string, cancel context.CancelFunc) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.operations[id] = cancel
}
func (s *Server) finishOperation(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.operations, id)
}

// finishWith journals the operation's last event and frees the session as
// one step: whoever reads the event finds no operation in progress.
func (s *Server) finishWith(id, op, kind string, payload any) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.journal(id, op, kind, payload)
	delete(s.operations, id)
}

// journal appends an event whose failure stops nothing: it is logged, since
// the client that waits for the event is never told.
func (s *Server) journal(id, op, kind string, payload any) {
	if _, err := s.events.Append(id, op, kind, payload); err != nil {
		s.deps.Log("session " + id + ": " + kind + " of operation " + op + " is missing from its journal: " + err.Error())
	}
}

func (s *Server) cancelOperation(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	cancel := s.operations[id]
	if cancel == nil {
		return false
	}
	cancel()
	return true
}

func (s *Server) apiRoutes() *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/sessions", s.handleCreateSession)
	mux.HandleFunc("GET /v1/sessions", s.handleListSessions)
	mux.HandleFunc("GET /v1/sessions/{id}", s.handleGetSession)
	mux.HandleFunc("PATCH /v1/sessions/{id}", s.handleSetSessionTitle)
	mux.HandleFunc("POST /v1/sessions/{id}/model", s.handleChangeSessionModel)
	mux.HandleFunc("POST /v1/sessions/{id}/mode", s.handleSetSessionMode)
	mux.HandleFunc("POST /v1/sessions/{id}/turns", s.handleStartTurn)
	mux.HandleFunc("GET /v1/sessions/{id}/events", s.handleEvents)
	mux.HandleFunc("POST /v1/sessions/{id}/approvals/{call_id}", s.handleApproval)
	mux.HandleFunc("POST /v1/sessions/{id}/cancel", s.handleCancel)
	mux.HandleFunc("POST /v1/sessions/{id}/close", s.handleCloseSession)
	mux.HandleFunc("GET /v1/sessions/{id}/limits", s.handleGetLimits)
	mux.HandleFunc("POST /v1/sessions/{id}/budget-grants", s.handleGrantSessionBudget)
	mux.HandleFunc("GET /v1/sessions/{id}/ceremony", s.handleGetCeremony)
	mux.HandleFunc("POST /v1/sessions/{id}/ceremony", s.handleStartCeremony)
	mux.HandleFunc("GET /v1/approval-policy", s.handleGetApprovalPolicy)
	mux.HandleFunc("GET /v1/forged-tools", s.handleListForgedTools)
	mux.HandleFunc("GET /v1/catalog-tools", s.handleListCatalogTools)
	mux.HandleFunc("POST /v1/catalog-installs", s.handleInstallCatalogTool)
	mux.HandleFunc("GET /v1/servers", s.handleListServers)
	mux.HandleFunc("GET /v1/tools", s.handleTools)
	mux.HandleFunc("POST /v1/tool-calls", s.handleCreateToolCall)
	mux.HandleFunc("GET /v1/tool-calls/{id}", s.handleGetToolCall)
	mux.HandleFunc("POST /v1/tool-calls/{id}/decisions", s.handleToolDecision)
	return mux
}

func (s *Server) APIHandler() http.Handler {
	mux := s.apiRoutes()
	mux.Handle("/mcp", s.mcpHandler())
	mux.HandleFunc("POST /v1/operations/{verb}", s.handleOperation)
	return s.authenticated(mux)
}

func (s *Server) authenticated(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requestID := r.Header.Get("X-Request-Id")
		if !safeRequestID(requestID) {
			requestID, _ = newID()
		}
		w.Header().Set("X-Request-Id", requestID)
		p, ok := authenticate(r, s.principals)
		if !ok {
			writeError(w, requestID, http.StatusForbidden, "forbidden", "certificate is not authorized")
			return
		}
		ctx := context.WithValue(r.Context(), principalKey{}, p)
		ctx = context.WithValue(ctx, requestIDKey{}, requestID)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// operationHandlers serves the transport adapters from one router instance
// instead of rebuilding the REST and probe muxes on every call.
func (s *Server) operationHandlers() (api, probe http.Handler) {
	s.handlersOnce.Do(func() {
		s.operationAPI = s.authenticated(s.apiRoutes())
		s.operationProbe = s.ProbeHandler()
	})
	return s.operationAPI, s.operationProbe
}

func safeRequestID(id string) bool {
	if len(id) == 0 || len(id) > 128 {
		return false
	}
	for i := 0; i < len(id); i++ {
		if id[i] < 0x21 || id[i] > 0x7e {
			return false
		}
	}
	return true
}

func (s *Server) ProbeHandler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /livez", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusNoContent) })
	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, r *http.Request) {
		if s.deps.Ready == nil {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
		defer cancel()
		if err := s.deps.Ready(ctx); err != nil {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	return mux
}

func (s *Server) Serve(ctx context.Context) error {
	tlsConfig, err := serverTLSConfig(s.Config)
	if err != nil {
		return err
	}
	api := &http.Server{Addr: s.Config.APIListen, Handler: s.APIHandler(), TLSConfig: tlsConfig, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 16 << 10}
	probe := &http.Server{Addr: s.Config.ProbeListen, Handler: s.ProbeHandler(), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 5 * time.Second}
	apiErr := make(chan error, 1)
	probeErr := make(chan error, 1)
	grpcErr := make(chan error, 1)
	var rpc *grpc.Server
	if s.Config.GRPCListen != "" {
		if rpc, err = s.grpcServer(); err != nil {
			return err
		}
		listener, err := net.Listen("tcp", s.Config.GRPCListen)
		if err != nil {
			rpc.Stop()
			return err
		}
		go func() { grpcErr <- rpc.Serve(listener) }()
	}
	go func() {
		err := api.ListenAndServeTLS("", "")
		if !errors.Is(err, http.ErrServerClosed) {
			apiErr <- err
		}
	}()
	go func() {
		err := probe.ListenAndServe()
		if !errors.Is(err, http.ErrServerClosed) {
			probeErr <- err
		}
	}()
	select {
	case <-ctx.Done():
	case err = <-apiErr:
	case err = <-probeErr:
	case err = <-grpcErr:
	}
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	// gRPC drains in-flight RPCs within the same window as the HTTP servers
	// and is only cut off when that window elapses.
	drained := make(chan struct{})
	go func() {
		if rpc != nil {
			rpc.GracefulStop()
		}
		close(drained)
	}()
	_ = api.Shutdown(shutdownCtx)
	_ = probe.Shutdown(shutdownCtx)
	select {
	case <-drained:
	case <-shutdownCtx.Done():
		if rpc != nil {
			rpc.Stop()
		}
	}
	return err
}

type principalKey struct{}
type requestIDKey struct{}

func principal(r *http.Request) Principal {
	p, _ := r.Context().Value(principalKey{}).(Principal)
	return p
}
func requestID(r *http.Request) string {
	id, _ := r.Context().Value(requestIDKey{}).(string)
	return id
}

func (s *Server) loadSession(ctx context.Context, rawID string) (domain.Session, error) {
	id, err := domain.NewSessionID(rawID)
	if err != nil {
		return domain.Session{}, err
	}
	return s.sessions.Load(ctx, id)
}

func isNotFound(err error) bool { return errors.Is(err, os.ErrNotExist) }
