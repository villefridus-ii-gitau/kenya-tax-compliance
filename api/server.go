// Package api exposes Kenya Tax Compliance over HTTP/JSON alongside the embedded
// Studio UI and one-line Mount onto any host *http.ServeMux.
package api

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/villefridus-ii-gitau/kenya-tax-compliance/engine"
	"github.com/villefridus-ii-gitau/kenya-tax-compliance/internal/fuzzy"
	"github.com/villefridus-ii-gitau/kenya-tax-compliance/oscu"
	"github.com/villefridus-ii-gitau/kenya-tax-compliance/receipt"
	"github.com/villefridus-ii-gitau/kenya-tax-compliance/routes"
	"github.com/villefridus-ii-gitau/kenya-tax-compliance/store"
	"github.com/villefridus-ii-gitau/kenya-tax-compliance/tax"
	"github.com/villefridus-ii-gitau/kenya-tax-compliance/taxhub"
	"github.com/villefridus-ii-gitau/kenya-tax-compliance/ui"
)

const (
	defaultMaxRequestBodyBytes int64 = 1 << 20  // 1 MiB
	maxConfiguredBodyBytes     int64 = 32 << 20 // 32 MiB
)

// MountOptions controls attaching the API to a host *http.ServeMux.
type MountOptions struct {
	Prefix                 string
	Middleware             func(http.Handler) http.Handler
	TrustHostAuthorization bool
	ResolveTenant          func(*http.Request) (string, error)
	MaxRequestBodyBytes    int64
	VerifyFunc             func(context.Context) (any, error)
}

// ServerOptions configures a standalone Server.
type ServerOptions struct {
	MaxRequestBodyBytes int64
	Middleware          func(http.Handler) http.Handler
	// TrustHostAuthorization lets Middleware supply authentication and authorization.
	// It has effect only when Middleware is configured.
	TrustHostAuthorization bool
	// ResolveTenant binds fiscal requests to an authenticated tenant. A denial
	// or an explicit tenant elsewhere in the request that differs returns 403.
	ResolveTenant func(*http.Request) (string, error)
	VerifyFunc    func(context.Context) (any, error)
}

// Server is the HTTP/JSON handler for Kenya Tax Compliance.
type Server struct {
	Hub     *taxhub.TaxHub
	mux     *http.ServeMux
	handler http.Handler
	opts    ServerOptions
}

// NewServer constructs a Server with default options.
func NewServer(hub *taxhub.TaxHub) *Server {
	return NewServerWithOptions(hub, ServerOptions{})
}

// NewServerWithOptions constructs a Server with custom options and middleware.
func NewServerWithOptions(hub *taxhub.TaxHub, opts ServerOptions) *Server {
	if opts.MaxRequestBodyBytes <= 0 {
		opts.MaxRequestBodyBytes = defaultMaxRequestBodyBytes
	}
	opts.MaxRequestBodyBytes = min(opts.MaxRequestBodyBytes, maxConfiguredBodyBytes)
	s := &Server{Hub: hub, mux: http.NewServeMux(), opts: opts}
	s.registerRoutes()
	var h http.Handler = s.mux
	if opts.Middleware != nil {
		h = opts.Middleware(h)
	}
	s.handler = h
	return s
}

// Mount attaches the Kenya Tax Compliance API and Studio UI to mux under opts.Prefix.
func Mount(mux *http.ServeMux, hub *taxhub.TaxHub, opts MountOptions) (srv *Server, err error) {
	if mux == nil {
		return nil, errors.New("mux is required")
	}
	if hub == nil {
		return nil, errors.New("hub is required")
	}
	if err := routes.ValidatePrefix(opts.Prefix); err != nil {
		return nil, err
	}
	srv = NewServerWithOptions(hub, ServerOptions{
		Middleware:             opts.Middleware,
		TrustHostAuthorization: opts.TrustHostAuthorization,
		ResolveTenant:          opts.ResolveTenant,
		MaxRequestBodyBytes:    opts.MaxRequestBodyBytes,
		VerifyFunc:             opts.VerifyFunc,
	})
	prefix := routes.NormalizePrefix(opts.Prefix)
	defer func() {
		if rec := recover(); rec != nil {
			srv, err = nil, fmt.Errorf("mount prefix %q failed: %v", prefix, rec)
		}
	}()
	if prefix == "" {
		mux.Handle("/", srv)
	} else {
		mux.Handle(prefix+"/", http.StripPrefix(prefix, srv))
	}
	return srv, nil
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if s == nil || s.Hub == nil || s.Hub.Store == nil || s.Hub.Engine == nil ||
		s.Hub.OSCU == nil || s.Hub.Policy == nil || s.Hub.Audit == nil || s.handler == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "tax server is not configured")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("X-Frame-Options", "SAMEORIGIN")
	w.Header().Set("Referrer-Policy", "no-referrer")
	s.handler.ServeHTTP(w, r)
}

func (s *Server) registerRoutes() {
	public := func(path string, h http.HandlerFunc, methods ...string) {
		s.mux.HandleFunc(path, allowMethods(h, methods...))
	}
	private := func(path string, h http.HandlerFunc, methods ...string) {
		public(path, s.requireAuth(h), methods...)
	}
	public(routes.PathHealth, s.handleHealth, http.MethodGet)
	public(routes.PathRoutes, s.handleRoutes, http.MethodGet)
	private(routes.PathReadiness, s.handleReadiness, http.MethodGet)
	private(routes.PathVerifyRun, s.handleVerifyRun, http.MethodPost)

	public(routes.PathTaxCalculate, s.handleTaxCalculate, http.MethodPost)
	public(routes.PathTaxInvoiceCalc, s.handleTaxInvoiceCalc, http.MethodPost)
	public(routes.PathTaxSuggest, s.handleTaxSuggest, http.MethodGet)
	public(routes.PathTaxGuide, s.handleTaxGuide, http.MethodGet)
	public(routes.PathTaxSchedules, s.handleTaxSchedules, http.MethodGet)
	public(routes.PathTaxStatutory, s.handleTaxStatutory, http.MethodPost)

	private(routes.PathSellers, s.handleSellers, http.MethodPost)
	private(routes.PathDeviceInit, s.handleDeviceInit, http.MethodPost)
	private(routes.PathInvoices, s.handleInvoices, http.MethodGet, http.MethodPost)
	s.mux.HandleFunc(routes.PathInvoices+"/", s.requireAuth(s.handleInvoiceSubpath))
	private(routes.PathCreditNotes, s.handleCreditNotes, http.MethodPost)
	private(routes.PathVATReturn, s.handleVATReturn, http.MethodGet)

	private(routes.PathOSCUCodeList, s.handleOSCUCodeList, http.MethodGet)
	private(routes.PathOSCUItemClasses, s.handleOSCUItemClasses, http.MethodGet)
	private(routes.PathOSCUBranches, s.handleOSCUBranches, http.MethodGet)
	private(routes.PathOSCUNotices, s.handleOSCUNotices, http.MethodGet)
	private(routes.PathOSCUCustomer, s.handleOSCUCustomer, http.MethodGet)
	private(routes.PathOSCUBhfCustomer, s.handleOSCUBhfCustomer, http.MethodPost)
	private(routes.PathOSCUBhfUser, s.handleOSCUBhfUser, http.MethodPost)
	private(routes.PathOSCUBhfInsurance, s.handleOSCUBhfInsurance, http.MethodPost)
	private(routes.PathOSCUItems, s.handleOSCUItems, http.MethodGet, http.MethodPost)
	private(routes.PathOSCUComposition, s.handleOSCUComposition, http.MethodPost)
	private(routes.PathOSCUImports, s.handleOSCUImports, http.MethodGet, http.MethodPost)
	private(routes.PathOSCUPurchases, s.handleOSCUPurchases, http.MethodGet, http.MethodPost)
	private(routes.PathOSCUStockIO, s.handleOSCUStockIO, http.MethodGet, http.MethodPost)
	private(routes.PathOSCUStockMaster, s.handleOSCUStockMaster, http.MethodPost)

	public(routes.PathWebhookKRAOSCU, s.handleWebhook, http.MethodPost)
	private(routes.PathAudit, s.handleAuditList, http.MethodGet)
	private(routes.PathAuditVerify, s.handleAuditVerify, http.MethodGet)

	uiFS := http.FileServer(http.FS(ui.Files))
	s.mux.Handle(routes.PathUI, http.StripPrefix(routes.PathUI, uiFS))
	s.mux.HandleFunc("/", s.handleNotFound)
}

func allowMethods(h http.HandlerFunc, methods ...string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if requireMethod(w, r, methods...) {
			h(w, r)
		}
	}
}

func requireMethod(w http.ResponseWriter, r *http.Request, methods ...string) bool {
	for _, method := range methods {
		if r.Method == method {
			return true
		}
	}
	w.Header().Set("Allow", strings.Join(methods, ", "))
	writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
	return false
}

func (s *Server) requireAuth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !s.authorize(w, r) {
			return
		}
		requested := strings.TrimSpace(queryAlias(r, "tenant_id", "tenantId", "tenant"))
		scope := tenantScope{id: requested, bound: requested != ""}
		if s.opts.ResolveTenant != nil {
			tenant, err := s.opts.ResolveTenant(r)
			if err != nil || tenant == "" || (requested != "" && tenant != requested) {
				writeJSONError(w, http.StatusForbidden, "tenant access denied")
				return
			}
			scope = tenantScope{id: tenant, bound: true}
		}
		if scope.id == "" {
			scope.id = s.Hub.Config.DefaultTenant
		}
		if err := store.ValidateTenantID(scope.id); err != nil {
			writeJSONError(w, http.StatusBadRequest, err.Error())
			return
		}
		next(w, r.WithContext(context.WithValue(r.Context(), tenantScopeKey{}, scope)))
	}
}

func (s *Server) authorize(w http.ResponseWriter, r *http.Request) bool {
	if s.opts.TrustHostAuthorization && s.opts.Middleware != nil {
		return true
	}
	tok := strings.TrimSpace(s.Hub.Config.APIAuthToken)
	if tok == "" {
		if s.Hub.Config.AllowUnauthenticatedMutations && s.Hub.OSCU.Environment() == oscu.EnvLocal {
			if !sameOriginRequest(r) {
				writeJSONError(w, http.StatusForbidden, "cross-origin requests require authorization")
				return false
			}
			return true
		}
		writeJSONError(w, http.StatusServiceUnavailable, "fiscal endpoints require configured authorization")
		return false
	}
	authz := strings.TrimSpace(r.Header.Get("Authorization"))
	if !strings.HasPrefix(authz, "Bearer ") {
		w.Header().Set("WWW-Authenticate", "Bearer")
		writeJSONError(w, http.StatusUnauthorized, "missing Bearer authorization token")
		return false
	}
	supplied := strings.TrimPrefix(authz, "Bearer ")
	got, want := sha256.Sum256([]byte(supplied)), sha256.Sum256([]byte(tok))
	if subtle.ConstantTimeCompare(got[:], want[:]) != 1 {
		writeJSONError(w, http.StatusForbidden, "invalid authorization token")
		return false
	}
	return true
}

func sameOriginRequest(r *http.Request) bool {
	switch r.Header.Get("Sec-Fetch-Site") {
	case "same-site", "cross-site":
		return false
	}
	origin := r.Header.Get("Origin")
	if origin == "" {
		return true
	}
	u, err := url.Parse(origin)
	return err == nil && (u.Scheme == "https" || u.Scheme == "http") && strings.EqualFold(u.Host, r.Host)
}

func (s *Server) decodeJSON(w http.ResponseWriter, r *http.Request, dst any) bool {
	if value := r.Header.Get("Content-Type"); value != "" {
		mediaType, _, err := mime.ParseMediaType(value)
		if err != nil || (mediaType != "application/json" && !strings.HasSuffix(mediaType, "+json")) {
			writeJSONError(w, http.StatusUnsupportedMediaType, "expected application/json")
			return false
		}
	}
	body := http.MaxBytesReader(w, r.Body, s.opts.MaxRequestBodyBytes)
	defer body.Close()
	raw, err := io.ReadAll(body)
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		writeJSONError(w, http.StatusRequestEntityTooLarge, "request body too large")
		return false
	}
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, "expected a single JSON object")
		return false
	}
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || raw[0] != '{' {
		writeJSONError(w, http.StatusBadRequest, "expected a JSON object")
		return false
	}
	// Reject unknown fields: a misspelled key ("unit_price_cent") must fail
	// loudly instead of being silently dropped while the real amount
	// defaults to zero. Field-level decode errors name the offending
	// field; pure syntax errors stay generic.
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		if strings.Contains(err.Error(), "unknown field") || strings.Contains(err.Error(), "cannot unmarshal") {
			writeJSONError(w, http.StatusBadRequest, "invalid JSON request: "+err.Error())
		} else {
			writeJSONError(w, http.StatusBadRequest, "invalid JSON request")
		}
		return false
	}
	var trailing any
	if err := dec.Decode(&trailing); !errors.Is(err, io.EOF) {
		writeJSONError(w, http.StatusBadRequest, "expected a single JSON object")
		return false
	}
	return true
}

type tenantScopeKey struct{}

type tenantScope struct {
	id    string
	bound bool
}

// queryAlias returns the first non-empty value among equivalent query
// parameter spellings, so ?tenantId= / ?q= / ?pin= style mistakes do not
// silently fall through to defaults for a different tenant or query.
func queryAlias(r *http.Request, names ...string) string {
	q := r.URL.Query()
	for _, name := range names {
		if v := q.Get(name); v != "" {
			return v
		}
	}
	return ""
}

func scopeOf(r *http.Request) (tenantScope, bool) {
	scope, ok := r.Context().Value(tenantScopeKey{}).(tenantScope)
	return scope, ok
}

func (s *Server) tenant(r *http.Request) string {
	if scope, ok := scopeOf(r); ok && scope.id != "" {
		return scope.id
	}
	if s.Hub != nil {
		return s.Hub.Config.DefaultTenant
	}
	return ""
}

func bindTenant(w http.ResponseWriter, r *http.Request, tenant *string) bool {
	scope, _ := scopeOf(r)
	*tenant = strings.TrimSpace(*tenant)
	if *tenant == "" {
		*tenant = scope.id
	} else if scope.bound && *tenant != scope.id {
		writeJSONError(w, http.StatusForbidden, "tenant access denied")
		return false
	}
	if err := store.ValidateTenantID(*tenant); err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return false
	}
	return true
}

func (s *Server) handleHealth(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"status":           "ok",
		"store_driver":     s.Hub.Store.DriverInfo(),
		"oscu_transport":   s.Hub.OSCU.Name(),
		"oscu_environment": s.Hub.OSCU.Environment(),
		"evidence_source":  s.Hub.OSCU.EvidenceSource(),
	})
}

func (s *Server) handleRoutes(w http.ResponseWriter, r *http.Request) {
	cat := r.URL.Query().Get("category")
	list, err := routes.ResolveCategory(cat)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"routes": list})
}

func (s *Server) handleReadiness(w http.ResponseWriter, r *http.Request) {
	rep, err := s.Hub.Engine.Readiness(r.Context(), s.tenant(r))
	writeFiscalResult(w, rep, err)
}

func (s *Server) handleVerifyRun(w http.ResponseWriter, r *http.Request) {
	if s.opts.VerifyFunc == nil {
		rep, err := s.Hub.Audit.VerifyChain(r.Context(), s.tenant(r))
		writeFiscalResult(w, rep, err)
		return
	}
	res, err := s.opts.VerifyFunc(r.Context())
	writeFiscalResult(w, res, err)
}

func (s *Server) handleTaxCalculate(w http.ResponseWriter, r *http.Request) {
	var in tax.PriceInput
	if !s.decodeJSON(w, r, &in) {
		return
	}
	res, err := s.Hub.Policy.CalculatePrice(in)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleTaxInvoiceCalc(w http.ResponseWriter, r *http.Request) {
	var in tax.InvoiceInput
	if !s.decodeJSON(w, r, &in) {
		return
	}
	res, err := s.Hub.Policy.CalculateInvoice(in)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleTaxSuggest(w http.ResponseWriter, r *http.Request) {
	q := queryAlias(r, "q", "query", "search", "text")
	writeJSON(w, http.StatusOK, map[string]any{"suggestions": tax.SuggestTax(q)})
}

func (s *Server) handleTaxGuide(w http.ResponseWriter, r *http.Request) {
	code := queryAlias(r, "code", "tax_code", "kind")
	if code != "" {
		g, err := tax.GetTaxGuide(code)
		if err != nil {
			writeJSONError(w, http.StatusNotFound, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, g)
		return
	}
	q := queryAlias(r, "q", "query", "search", "text")
	writeJSON(w, http.StatusOK, map[string]any{
		"tax_types": tax.AllTaxTypes(),
		"guides":    tax.SearchTaxGuide(q),
	})
}

func (s *Server) handleTaxSchedules(w http.ResponseWriter, r *http.Request) {
	var tt tax.TaxType
	if raw := r.URL.Query().Get("tax_type"); raw != "" {
		norm, err := tax.NormalizeTaxType(raw)
		if err != nil {
			writeJSONError(w, http.StatusBadRequest, err.Error())
			return
		}
		tt = norm
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": tax.VATScheduleItems(tt)})
}

var statutoryKinds = []string{"wht", "whvat", "tot", "mri", "excise", "betting_excise", "tourism", "sept", "paye", "paye_for_month", "import", "cit", "cit_for_year", "cgt"}

// normalizeStatutoryKind resolves kind spellings ("withholding_tax",
// "PayE-for-Month", "rental income") to canonical kinds; "" when unknown.
func normalizeStatutoryKind(raw string) string {
	switch fuzzy.Key(raw) {
	case "wht", "withholdingtax", "withholding":
		return "wht"
	case "whvat", "withholdingvat":
		return "whvat"
	case "tot", "turnovertax", "turnover":
		return "tot"
	case "mri", "rentalincome", "monthlyrentalincome", "rentaltax":
		return "mri"
	case "excise", "exciseduty":
		return "excise"
	case "bettingexcise", "bettinggamingexcise", "gamingexcise", "bettinggaming":
		return "betting_excise"
	case "tourism", "ctdl", "tourismlevy", "cateringlevy":
		return "tourism"
	case "sept", "dst", "significanteconomicpresencetax":
		return "sept"
	case "paye":
		return "paye"
	case "payeformonth", "datedpaye":
		return "paye_for_month"
	case "import", "customs", "importduty", "importduties", "customsduty":
		return "import"
	case "cit", "corporatetax", "corporationtax":
		return "cit"
	case "citforyear", "datedcit":
		return "cit_for_year"
	case "cgt", "capitalgains", "capitalgainstax":
		return "cgt"
	}
	return ""
}

func (s *Server) handleTaxStatutory(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Kind          string                       `json:"kind"`
		AmountCents   int64                        `json:"amount_cents"`
		WHTCategory   tax.WHTCategory              `json:"wht_category"`
		Resident      *bool                        `json:"resident"`
		IncomeYear    int                          `json:"income_year"`
		Excise        tax.ExciseInput              `json:"excise"`
		BettingExcise tax.BettingGamingExciseInput `json:"betting_excise"`
		IncludeVAT    bool                         `json:"include_vat"`
		PriceMode     tax.PriceMode                `json:"price_mode"`
		PAYE          tax.PAYEInput                `json:"paye"`
		PayrollMonth  string                       `json:"payroll_month"`
		Import        tax.ImportDutyInput          `json:"import"`
	}
	if !s.decodeJSON(w, r, &req) {
		return
	}
	resident := req.Resident != nil && *req.Resident
	switch normalizeStatutoryKind(req.Kind) {
	case "wht":
		res, err := s.Hub.Policy.CalculateWithholdingTax(req.AmountCents, req.WHTCategory, resident)
		writeResult(w, res, err)
	case "whvat":
		res, err := tax.CalculateWithholdingVAT(req.AmountCents)
		writeResult(w, res, err)
	case "tot":
		res, err := s.Hub.Policy.CalculateTurnoverTax(req.AmountCents)
		writeResult(w, res, err)
	case "mri":
		res, err := tax.CalculateMonthlyRentalIncome(req.AmountCents)
		writeResult(w, res, err)
	case "excise":
		res, err := tax.CalculateExciseDuty(req.Excise)
		writeResult(w, res, err)
	case "betting_excise":
		res, err := tax.CalculateBettingGamingExcise(req.BettingExcise)
		writeResult(w, res, err)
	case "tourism":
		res, err := tax.CalculateTourismLevy(req.AmountCents, req.IncludeVAT, req.PriceMode)
		writeResult(w, res, err)
	case "sept":
		res, err := tax.CalculateSEPT(req.AmountCents)
		writeResult(w, res, err)
	case "paye":
		res, err := tax.CalculatePAYE(req.PAYE)
		writeResult(w, res, err)
	case "paye_for_month":
		res, err := tax.CalculatePAYEForMonth(req.PAYE, req.PayrollMonth)
		writeResult(w, res, err)
	case "import":
		res, err := tax.CalculateImportDuties(req.Import)
		writeResult(w, res, err)
	case "cit":
		writeJSON(w, http.StatusOK, map[string]any{"tax_cents": tax.CalculateCIT(req.AmountCents, resident)})
	case "cit_for_year":
		if req.Resident == nil {
			writeJSONError(w, http.StatusBadRequest, "resident is required for cit_for_year")
			return
		}
		res, err := tax.CalculateCITForYear(req.AmountCents, resident, req.IncomeYear)
		writeResult(w, res, err)
	case "cgt":
		writeJSON(w, http.StatusOK, map[string]any{"tax_cents": tax.CalculateCGT(req.AmountCents)})
	default:
		writeJSONError(w, http.StatusBadRequest, fmt.Sprintf("unknown statutory tax kind %q (expected one of: wht, whvat, tot, mri, excise, betting_excise, tourism, sept, paye, paye_for_month, import, cit, cit_for_year, cgt)%s",
			req.Kind, fuzzy.DidYouMean(req.Kind, statutoryKinds)))
	}
}

func (s *Server) handleSellers(w http.ResponseWriter, r *http.Request) {
	var sc store.SellerConfig
	if !s.decodeJSON(w, r, &sc) || !bindTenant(w, r, &sc.TenantID) {
		return
	}
	res, err := s.Hub.Engine.ConfigureSeller(r.Context(), sc)
	writeFiscalResult(w, res, err)
}

func (s *Server) handleDeviceInit(w http.ResponseWriter, r *http.Request) {
	res, err := s.Hub.Engine.InitializeDevice(r.Context(), s.tenant(r))
	if err != nil {
		writeFiscalResult(w, nil, err)
		return
	}
	// Never return cmcKey over the public HTTP API
	if res != nil {
		cp := *res
		cp.Data.Info.CmcKey = "[REDACTED]"
		writeJSON(w, http.StatusOK, cp)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleInvoices(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		limit, err := intQuery(r, "limit", 100, 1, 500)
		if err != nil {
			writeJSONError(w, http.StatusBadRequest, err.Error())
			return
		}
		offset, err := intQuery(r, "offset", 0, 0, 1_000_000)
		if err != nil {
			writeJSONError(w, http.StatusBadRequest, err.Error())
			return
		}
		docs, err := s.Hub.Store.ListDocuments(r.Context(), store.Filter{TenantID: s.tenant(r), Limit: limit + 1, Offset: offset})
		out := make(map[string]any, 2)
		if len(docs) > limit {
			docs = docs[:limit]
			out["next_offset"] = offset + limit
		}
		summaries := make([]store.FiscalDocument, 0, len(docs))
		for _, doc := range docs {
			summary := *doc
			summary.CanonicalSnapshot, summary.RequestSnapshot = nil, nil
			summary.ResponseSnapshot, summary.ReceiptSnapshot = nil, nil
			summaries = append(summaries, summary)
		}
		out["documents"] = summaries
		writeFiscalResult(w, out, err)
	case http.MethodPost:
		var req engine.InvoiceRequest
		if !s.decodeJSON(w, r, &req) || !bindTenant(w, r, &req.TenantID) {
			return
		}
		res, err := s.Hub.Engine.CreateInvoice(r.Context(), req)
		writeSubmission(w, http.StatusCreated, res, err)
	}
}

func intQuery(r *http.Request, key string, fallback, lower, upper int) (int, error) {
	raw := r.URL.Query().Get(key)
	if raw == "" {
		return fallback, nil
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < lower || n > upper {
		return 0, fmt.Errorf("%s must be between %d and %d", key, lower, upper)
	}
	return n, nil
}

func (s *Server) handleInvoiceSubpath(w http.ResponseWriter, r *http.Request) {
	rest := strings.TrimPrefix(r.URL.Path, routes.PathInvoices+"/")
	parts := strings.Split(strings.Trim(rest, "/"), "/")
	if len(parts) == 0 || parts[0] == "" {
		s.handleNotFound(w, r)
		return
	}
	docID := parts[0]
	tid := s.tenant(r)

	if len(parts) == 1 {
		if !requireMethod(w, r, http.MethodGet) {
			return
		}
		doc, err := s.Hub.Store.GetDocument(r.Context(), tid, docID)
		writeFiscalResult(w, doc, err)
		return
	}

	if len(parts) == 2 {
		switch fuzzy.Key(parts[1]) {
		case "receipt", "render", "print":
			if !requireMethod(w, r, http.MethodGet) {
				return
			}
			fmtStr := queryAlias(r, "format", "fmt")
			data, ct, err := s.Hub.Engine.RenderReceipt(r.Context(), tid, docID, fmtStr)
			if err != nil {
				writeFiscalResult(w, nil, err)
				return
			}
			w.Header().Set("Content-Type", ct)
			if strings.HasPrefix(ct, "text/html") {
				w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; img-src data:; sandbox")
			}
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(data)
			return
		case "qr", "qrcode":
			if !requireMethod(w, r, http.MethodGet) {
				return
			}
			doc, err := s.Hub.Store.GetDocument(r.Context(), tid, docID)
			if err != nil {
				writeFiscalResult(w, nil, err)
				return
			}
			if doc.Status != store.StatusAccepted || !doc.EvidenceComplete || doc.Evidence.VerificationURL == "" {
				writeJSONError(w, http.StatusConflict, "invoice has no KRA verification QR URL yet")
				return
			}
			if strings.EqualFold(queryAlias(r, "format", "fmt"), "svg") {
				svg, err := receipt.GenerateQRSVG(doc.Evidence.VerificationURL, 5)
				if err != nil {
					writeJSONError(w, http.StatusInternalServerError, err.Error())
					return
				}
				w.Header().Set("Content-Type", "image/svg+xml")
				_, _ = w.Write([]byte(svg))
				return
			}
			png, err := receipt.GenerateQRPNG(doc.Evidence.VerificationURL, 220)
			if err != nil {
				writeJSONError(w, http.StatusInternalServerError, err.Error())
				return
			}
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(png)
			return
		case "retry", "resubmit":
			if !requireMethod(w, r, http.MethodPost) {
				return
			}
			res, err := s.Hub.Engine.RetryDocument(r.Context(), tid, docID)
			writeSubmission(w, http.StatusOK, res, err)
			return
		case "reconcile", "resolve":
			if !requireMethod(w, r, http.MethodPost) {
				return
			}
			var dec engine.ReconcileDecision
			if !s.decodeJSON(w, r, &dec) || !bindTenant(w, r, &dec.TenantID) {
				return
			}
			if dec.TenantID != tid {
				writeJSONError(w, http.StatusForbidden, "tenant access denied")
				return
			}
			dec.DocumentID = docID
			res, err := s.Hub.Engine.ReconcileDocument(r.Context(), dec)
			writeFiscalResult(w, res, err)
			return
		}
		writeJSON(w, http.StatusNotFound, map[string]any{
			"error": "invoice action not found",
			"path":  r.URL.Path,
			"suggestions": []string{
				routes.PathInvoices + "/" + docID + "/receipt",
				routes.PathInvoices + "/" + docID + "/qr",
				routes.PathInvoices + "/" + docID + "/retry",
				routes.PathInvoices + "/" + docID + "/reconcile",
			},
		})
		return
	}
	s.handleNotFound(w, r)
}

func (s *Server) handleCreditNotes(w http.ResponseWriter, r *http.Request) {
	var req engine.CreditNoteRequest
	if !s.decodeJSON(w, r, &req) || !bindTenant(w, r, &req.TenantID) {
		return
	}
	res, err := s.Hub.Engine.IssueCreditNote(r.Context(), req)
	writeSubmission(w, http.StatusOK, res, err)
}

func (s *Server) handleVATReturn(w http.ResponseWriter, r *http.Request) {
	rep, err := s.Hub.Engine.VATReturnSummary(r.Context(), s.tenant(r), nil, nil)
	writeFiscalResult(w, rep, err)
}

func since(r *http.Request) string {
	return queryAlias(r, "last_req_dt", "lastReqDt", "last_req_date", "since")
}

func (s *Server) handleOSCUCodeList(w http.ResponseWriter, r *http.Request) {
	res, err := s.Hub.Engine.SyncCodes(r.Context(), s.tenant(r), since(r))
	writeFiscalResult(w, res, err)
}

func (s *Server) handleOSCUItemClasses(w http.ResponseWriter, r *http.Request) {
	res, err := s.Hub.Engine.SyncItemClasses(r.Context(), s.tenant(r), since(r))
	writeFiscalResult(w, res, err)
}

func (s *Server) handleOSCUBranches(w http.ResponseWriter, r *http.Request) {
	res, err := s.Hub.Engine.ListBranches(r.Context(), s.tenant(r), since(r))
	writeFiscalResult(w, res, err)
}

func (s *Server) handleOSCUNotices(w http.ResponseWriter, r *http.Request) {
	res, err := s.Hub.Engine.ListNotices(r.Context(), s.tenant(r), since(r))
	writeFiscalResult(w, res, err)
}

func (s *Server) handleOSCUCustomer(w http.ResponseWriter, r *http.Request) {
	res, err := s.Hub.Engine.VerifyCustomerPIN(r.Context(), s.tenant(r), queryAlias(r, "pin", "customer_pin", "cust_tin", "customerPin"))
	writeFiscalResult(w, res, err)
}

func (s *Server) handleOSCUBhfCustomer(w http.ResponseWriter, r *http.Request) {
	var req oscu.SaveBranchCustomerRequest
	if !s.decodeJSON(w, r, &req) {
		return
	}
	res, err := s.Hub.Engine.SaveBranchCustomer(r.Context(), s.tenant(r), req)
	writeFiscalResult(w, res, err)
}

func (s *Server) handleOSCUBhfUser(w http.ResponseWriter, r *http.Request) {
	var req oscu.SaveBranchUserRequest
	if !s.decodeJSON(w, r, &req) {
		return
	}
	res, err := s.Hub.Engine.SaveBranchUser(r.Context(), s.tenant(r), req)
	writeFiscalResult(w, res, err)
}

func (s *Server) handleOSCUBhfInsurance(w http.ResponseWriter, r *http.Request) {
	var req oscu.SaveBranchInsuranceRequest
	if !s.decodeJSON(w, r, &req) {
		return
	}
	res, err := s.Hub.Engine.SaveBranchInsurance(r.Context(), s.tenant(r), req)
	writeFiscalResult(w, res, err)
}

func (s *Server) handleOSCUItems(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		res, err := s.Hub.Engine.ListItems(r.Context(), s.tenant(r), since(r))
		writeFiscalResult(w, res, err)
		return
	}
	var req oscu.SaveItemRequest
	if !s.decodeJSON(w, r, &req) {
		return
	}
	res, err := s.Hub.Engine.RegisterItem(r.Context(), s.tenant(r), req)
	writeFiscalResult(w, res, err)
}

func (s *Server) handleOSCUComposition(w http.ResponseWriter, r *http.Request) {
	var req oscu.SaveItemCompositionRequest
	if !s.decodeJSON(w, r, &req) {
		return
	}
	res, err := s.Hub.Engine.SaveItemComposition(r.Context(), s.tenant(r), req)
	writeFiscalResult(w, res, err)
}

func (s *Server) handleOSCUImports(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		res, err := s.Hub.Engine.ListImportItems(r.Context(), s.tenant(r), since(r))
		writeFiscalResult(w, res, err)
		return
	}
	var req oscu.UpdateImportItemRequest
	if !s.decodeJSON(w, r, &req) {
		return
	}
	res, err := s.Hub.Engine.UpdateImportItem(r.Context(), s.tenant(r), req)
	writeFiscalResult(w, res, err)
}

func (s *Server) handleOSCUPurchases(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		res, err := s.Hub.Engine.FetchSupplierPurchases(r.Context(), s.tenant(r), since(r))
		writeFiscalResult(w, res, err)
		return
	}
	var req oscu.InsertPurchaseRequest
	if !s.decodeJSON(w, r, &req) {
		return
	}
	res, err := s.Hub.Engine.RecordPurchase(r.Context(), s.tenant(r), req)
	writeFiscalResult(w, res, err)
}

func (s *Server) handleOSCUStockIO(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		res, err := s.Hub.Engine.ListStockMovements(r.Context(), s.tenant(r), since(r))
		writeFiscalResult(w, res, err)
		return
	}
	var req oscu.InsertStockIORequest
	if !s.decodeJSON(w, r, &req) {
		return
	}
	res, err := s.Hub.Engine.RecordStockIO(r.Context(), s.tenant(r), req)
	writeFiscalResult(w, res, err)
}

func (s *Server) handleOSCUStockMaster(w http.ResponseWriter, r *http.Request) {
	var req oscu.SaveStockMasterRequest
	if !s.decodeJSON(w, r, &req) {
		return
	}
	res, err := s.Hub.Engine.SyncStockMaster(r.Context(), s.tenant(r), req)
	writeFiscalResult(w, res, err)
}

func (s *Server) handleWebhook(w http.ResponseWriter, r *http.Request) {
	if !sameOriginRequest(r) {
		writeJSONError(w, http.StatusForbidden, "cross-origin webhook request")
		return
	}
	tenant := s.Hub.Config.DefaultTenant
	if requested := r.URL.Query().Get("tenant_id"); requested != "" && requested != tenant {
		writeJSONError(w, http.StatusForbidden, "webhook tenant access denied")
		return
	}
	reader := http.MaxBytesReader(w, r.Body, s.opts.MaxRequestBodyBytes)
	defer reader.Close()
	body, err := io.ReadAll(reader)
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		writeJSONError(w, http.StatusRequestEntityTooLarge, "webhook body too large")
		return
	}
	if err != nil || len(body) == 0 {
		writeJSONError(w, http.StatusBadRequest, "invalid webhook body")
		return
	}
	sig := r.Header.Get("X-KTC-Signature")
	if sig == "" {
		sig = r.Header.Get("X-KRA-Signature")
	}
	err = s.Hub.Engine.ProcessInboundCallback(r.Context(), tenant, body, sig)
	writeFiscalResult(w, map[string]string{"status": "accepted"}, err)
}

func (s *Server) handleAuditList(w http.ResponseWriter, r *http.Request) {
	list, err := s.Hub.Audit.List(r.Context(), store.Filter{TenantID: s.tenant(r), Limit: 200})
	writeFiscalResult(w, map[string]any{"entries": list}, err)
}

func (s *Server) handleAuditVerify(w http.ResponseWriter, r *http.Request) {
	ver, err := s.Hub.Audit.VerifyChain(r.Context(), s.tenant(r))
	writeFiscalResult(w, ver, err)
}

func (s *Server) handleNotFound(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusNotFound, map[string]any{
		"error":       "route not found",
		"path":        r.URL.Path,
		"suggestions": routes.SuggestRoute(r.URL.Path),
	})
}

func writeResult(w http.ResponseWriter, res any, err error) {
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func fiscalError(err error) (int, string) {
	var rejection *oscu.RejectionError
	switch {
	case errors.Is(err, store.ErrNotFound):
		return http.StatusNotFound, "record not found"
	case errors.Is(err, engine.ErrInvalidRequest):
		return http.StatusBadRequest, "invalid fiscal request"
	case errors.Is(err, engine.ErrSellerNotConfigured), errors.Is(err, engine.ErrDeviceNotInitialized):
		return http.StatusConflict, "seller or device setup is incomplete"
	case errors.Is(err, engine.ErrIdempotencyConflict), errors.Is(err, engine.ErrDuplicateInvoice):
		return http.StatusConflict, "fiscal request conflicts with an existing document"
	case errors.Is(err, engine.ErrBlindRetry), errors.Is(err, engine.ErrNotRetryable), errors.Is(err, engine.ErrNotReconcilable):
		return http.StatusConflict, "document state does not permit this operation"
	case errors.Is(err, engine.ErrSubmissionPending):
		return http.StatusConflict, "fiscal submission requires confirmation"
	case errors.Is(err, engine.ErrDisabled), errors.Is(err, engine.ErrWebhookNotConfigured),
		errors.Is(err, oscu.ErrTransportInactive), errors.Is(err, oscu.ErrMissingCmcKey):
		return http.StatusServiceUnavailable, "fiscal service is unavailable"
	case errors.Is(err, oscu.ErrProvider):
		return http.StatusBadGateway, "OSCU provider request failed"
	case errors.Is(err, engine.ErrInvalidWebhookSig):
		return http.StatusUnauthorized, "invalid webhook signature"
	case errors.Is(err, engine.ErrCreditExceedsBalance), errors.Is(err, engine.ErrOriginalNotAccepted):
		return http.StatusUnprocessableEntity, "credit note exceeds available balance or its original invoice is unavailable"
	case errors.Is(err, engine.ErrSubmissionRejected), errors.As(err, &rejection):
		return http.StatusUnprocessableEntity, "OSCU rejected the request"
	default:
		return http.StatusInternalServerError, "fiscal operation failed"
	}
}

func writeFiscalResult(w http.ResponseWriter, res any, err error) {
	if err != nil {
		status, msg := fiscalError(err)
		writeJSONError(w, status, msg)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func writeSubmission(w http.ResponseWriter, successStatus int, res *engine.InvoiceResult, err error) {
	if err != nil {
		status, msg := fiscalError(err)
		writeJSON(w, status, map[string]any{"error": msg, "result": res})
		return
	}
	writeJSON(w, successStatus, res)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeJSONError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}
