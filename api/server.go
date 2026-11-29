// Package api exposes Kenya Tax Compliance over HTTP/JSON alongside the embedded
// Studio UI and one-line Mount onto any host *http.ServeMux.
package api

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"strings"

	"github.com/kenya-tax-compliance/kenya-tax-compliance/engine"
	"github.com/kenya-tax-compliance/kenya-tax-compliance/oscu"
	"github.com/kenya-tax-compliance/kenya-tax-compliance/receipt"
	"github.com/kenya-tax-compliance/kenya-tax-compliance/routes"
	"github.com/kenya-tax-compliance/kenya-tax-compliance/store"
	"github.com/kenya-tax-compliance/kenya-tax-compliance/tax"
	"github.com/kenya-tax-compliance/kenya-tax-compliance/taxhub"
	"github.com/kenya-tax-compliance/kenya-tax-compliance/ui"
)

const (
	defaultMaxRequestBodyBytes int64 = 1 << 20 // 1 MiB
	maxSafeRequestBodyBytes    int64 = math.MaxInt64 - 1
)

// MountOptions controls attaching the API to a host *http.ServeMux.
type MountOptions struct {
	Prefix              string
	Middleware          func(http.Handler) http.Handler
	MaxRequestBodyBytes int64
	VerifyFunc          func(context.Context) (any, error)
}

// ServerOptions configures a standalone Server.
type ServerOptions struct {
	MaxRequestBodyBytes int64
	Middleware          func(http.Handler) http.Handler
	VerifyFunc          func(context.Context) (any, error)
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
	if opts.MaxRequestBodyBytes > maxSafeRequestBodyBytes {
		opts.MaxRequestBodyBytes = maxSafeRequestBodyBytes
	}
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
		Middleware:          opts.Middleware,
		MaxRequestBodyBytes: opts.MaxRequestBodyBytes,
		VerifyFunc:          opts.VerifyFunc,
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
	if s == nil || s.Hub == nil || s.Hub.Store == nil || s.Hub.Engine == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "tax server is not configured")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("X-Frame-Options", "SAMEORIGIN")
	s.handler.ServeHTTP(w, r)
}

func (s *Server) registerRoutes() {
	s.mux.HandleFunc(routes.PathHealth, s.handleHealth)
	s.mux.HandleFunc(routes.PathRoutes, s.handleRoutes)
	s.mux.HandleFunc(routes.PathReadiness, s.handleReadiness)
	s.mux.HandleFunc(routes.PathVerifyRun, s.requireAuth(s.handleVerifyRun))

	s.mux.HandleFunc(routes.PathTaxCalculate, s.handleTaxCalculate)
	s.mux.HandleFunc(routes.PathTaxInvoiceCalc, s.handleTaxInvoiceCalc)
	s.mux.HandleFunc(routes.PathTaxSuggest, s.handleTaxSuggest)
	s.mux.HandleFunc(routes.PathTaxGuide, s.handleTaxGuide)
	s.mux.HandleFunc(routes.PathTaxSchedules, s.handleTaxSchedules)
	s.mux.HandleFunc(routes.PathTaxStatutory, s.handleTaxStatutory)

	s.mux.HandleFunc(routes.PathSellers, s.requireAuth(s.handleSellers))
	s.mux.HandleFunc(routes.PathDeviceInit, s.requireAuth(s.handleDeviceInit))
	s.mux.HandleFunc(routes.PathInvoices, s.handleInvoices)
	s.mux.HandleFunc(routes.PathInvoices+"/", s.handleInvoiceSubpath)
	s.mux.HandleFunc(routes.PathCreditNotes, s.requireAuth(s.handleCreditNotes))
	s.mux.HandleFunc(routes.PathVATReturn, s.handleVATReturn)

	s.mux.HandleFunc(routes.PathOSCUCodeList, s.handleOSCUCodeList)
	s.mux.HandleFunc(routes.PathOSCUItemClasses, s.handleOSCUItemClasses)
	s.mux.HandleFunc(routes.PathOSCUBranches, s.handleOSCUBranches)
	s.mux.HandleFunc(routes.PathOSCUNotices, s.handleOSCUNotices)
	s.mux.HandleFunc(routes.PathOSCUCustomer, s.handleOSCUCustomer)
	s.mux.HandleFunc(routes.PathOSCUBhfCustomer, s.requireAuth(s.handleOSCUBhfCustomer))
	s.mux.HandleFunc(routes.PathOSCUBhfUser, s.requireAuth(s.handleOSCUBhfUser))
	s.mux.HandleFunc(routes.PathOSCUBhfInsurance, s.requireAuth(s.handleOSCUBhfInsurance))
	s.mux.HandleFunc(routes.PathOSCUItems, s.handleOSCUItems)
	s.mux.HandleFunc(routes.PathOSCUComposition, s.requireAuth(s.handleOSCUComposition))
	s.mux.HandleFunc(routes.PathOSCUImports, s.handleOSCUImports)
	s.mux.HandleFunc(routes.PathOSCUPurchases, s.handleOSCUPurchases)
	s.mux.HandleFunc(routes.PathOSCUStockIO, s.handleOSCUStockIO)
	s.mux.HandleFunc(routes.PathOSCUStockMaster, s.requireAuth(s.handleOSCUStockMaster))

	s.mux.HandleFunc(routes.PathWebhookKRAOSCU, s.handleWebhook)
	s.mux.HandleFunc(routes.PathAudit, s.handleAuditList)
	s.mux.HandleFunc(routes.PathAuditVerify, s.handleAuditVerify)

	uiFS := http.FileServer(http.FS(ui.Files))
	s.mux.Handle(routes.PathUI, http.StripPrefix(routes.PathUI, uiFS))
	s.mux.HandleFunc("/", s.handleNotFound)
}

func (s *Server) requireAuth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if s.authorizeMutation(w, r) {
			next(w, r)
		}
	}
}

func (s *Server) authorizeMutation(w http.ResponseWriter, r *http.Request) bool {
	if s.opts.Middleware != nil {
		return true
	}
	if s.Hub.Config.AllowUnauthenticatedMutations {
		return true
	}
	tok := strings.TrimSpace(s.Hub.Config.APIAuthToken)
	if tok == "" {
		writeJSONError(w, http.StatusServiceUnavailable, "mutating endpoints require Config.APIAuthToken or host middleware")
		return false
	}
	authz := strings.TrimSpace(r.Header.Get("Authorization"))
	if !strings.HasPrefix(authz, "Bearer ") {
		writeJSONError(w, http.StatusUnauthorized, "missing Bearer authorization token")
		return false
	}
	supplied := strings.TrimPrefix(authz, "Bearer ")
	if subtle.ConstantTimeCompare([]byte(supplied), []byte(tok)) != 1 {
		writeJSONError(w, http.StatusForbidden, "invalid authorization token")
		return false
	}
	return true
}

func (s *Server) decodeJSON(w http.ResponseWriter, r *http.Request, dst any) bool {
	defer r.Body.Close()
	lim := io.LimitReader(r.Body, s.opts.MaxRequestBodyBytes+1)
	raw, err := io.ReadAll(lim)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, "failed to read request body")
		return false
	}
	if int64(len(raw)) > s.opts.MaxRequestBodyBytes {
		writeJSONError(w, http.StatusRequestEntityTooLarge, "request body too large")
		return false
	}
	if err := json.Unmarshal(raw, dst); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return false
	}
	return true
}

func (s *Server) tenant(r *http.Request) string {
	if t := strings.TrimSpace(r.URL.Query().Get("tenant_id")); t != "" {
		return t
	}
	return s.Hub.Config.DefaultTenant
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
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, rep)
}

func (s *Server) handleVerifyRun(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSONError(w, http.StatusMethodNotAllowed, "use POST")
		return
	}
	if s.opts.VerifyFunc == nil {
		rep, err := s.Hub.Audit.VerifyChain(r.Context(), s.tenant(r))
		if err != nil {
			writeJSONError(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, rep)
		return
	}
	res, err := s.opts.VerifyFunc(r.Context())
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleTaxCalculate(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSONError(w, http.StatusMethodNotAllowed, "use POST")
		return
	}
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
	if r.Method != http.MethodPost {
		writeJSONError(w, http.StatusMethodNotAllowed, "use POST")
		return
	}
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
	q := r.URL.Query().Get("q")
	writeJSON(w, http.StatusOK, map[string]any{"suggestions": tax.SuggestTax(q)})
}

func (s *Server) handleTaxGuide(w http.ResponseWriter, r *http.Request) {
	code := r.URL.Query().Get("code")
	if code != "" {
		g, err := tax.GetTaxGuide(code)
		if err != nil {
			writeJSONError(w, http.StatusNotFound, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, g)
		return
	}
	q := r.URL.Query().Get("q")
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

func (s *Server) handleTaxStatutory(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSONError(w, http.StatusMethodNotAllowed, "use POST")
		return
	}
	var req struct {
		Kind            string          `json:"kind"` // wht, whvat, tot, mri, excise, tourism, sept, paye, import, cit, cgt
		AmountCents     int64           `json:"amount_cents"`
		WHTCategory     tax.WHTCategory `json:"wht_category"`
		Resident        bool            `json:"resident"`
		Excise          tax.ExciseInput `json:"excise"`
		IncludeVAT      bool            `json:"include_vat"`
		PriceMode       tax.PriceMode   `json:"price_mode"`
		PAYE            tax.PAYEInput   `json:"paye"`
		Import          tax.ImportDutyInput `json:"import"`
	}
	if !s.decodeJSON(w, r, &req) {
		return
	}
	switch strings.ToLower(strings.TrimSpace(req.Kind)) {
	case "wht":
		res, err := s.Hub.Policy.CalculateWithholdingTax(req.AmountCents, req.WHTCategory, req.Resident)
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
	case "tourism":
		res, err := tax.CalculateTourismLevy(req.AmountCents, req.IncludeVAT, req.PriceMode)
		writeResult(w, res, err)
	case "sept":
		res, err := tax.CalculateSEPT(req.AmountCents)
		writeResult(w, res, err)
	case "paye":
		res, err := tax.CalculatePAYE(req.PAYE)
		writeResult(w, res, err)
	case "import":
		res, err := tax.CalculateImportDuties(req.Import)
		writeResult(w, res, err)
	case "cit":
		writeJSON(w, http.StatusOK, map[string]any{"tax_cents": tax.CalculateCIT(req.AmountCents, req.Resident)})
	case "cgt":
		writeJSON(w, http.StatusOK, map[string]any{"tax_cents": tax.CalculateCGT(req.AmountCents)})
	default:
		writeJSONError(w, http.StatusBadRequest, "unknown statutory tax kind (expected wht, whvat, tot, mri, excise, tourism, sept, paye, import, cit, cgt)")
	}
}

func (s *Server) handleSellers(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSONError(w, http.StatusMethodNotAllowed, "use POST")
		return
	}
	var sc store.SellerConfig
	if !s.decodeJSON(w, r, &sc) {
		return
	}
	res, err := s.Hub.Engine.ConfigureSeller(r.Context(), sc)
	writeResult(w, res, err)
}

func (s *Server) handleDeviceInit(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSONError(w, http.StatusMethodNotAllowed, "use POST")
		return
	}
	res, err := s.Hub.Engine.InitializeDevice(r.Context(), s.tenant(r))
	if err != nil {
		writeJSONError(w, http.StatusBadGateway, err.Error())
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
		docs, err := s.Hub.Store.ListDocuments(r.Context(), store.Filter{TenantID: s.tenant(r)})
		writeResult(w, map[string]any{"documents": docs}, err)
	case http.MethodPost:
		if !s.authorizeMutation(w, r) {
			return
		}
		var req engine.InvoiceRequest
		if !s.decodeJSON(w, r, &req) {
			return
		}
		res, err := s.Hub.Engine.CreateInvoice(r.Context(), req)
		if err != nil {
			status := http.StatusBadRequest
			if res != nil {
				status = http.StatusUnprocessableEntity
			}
			writeJSON(w, status, map[string]any{"error": err.Error(), "result": res})
			return
		}
		writeJSON(w, http.StatusCreated, res)
	default:
		writeJSONError(w, http.StatusMethodNotAllowed, "use GET or POST")
	}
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

	if len(parts) == 1 && r.Method == http.MethodGet {
		doc, err := s.Hub.Store.GetDocument(r.Context(), tid, docID)
		if errors.Is(err, store.ErrNotFound) {
			writeJSONError(w, http.StatusNotFound, "invoice not found")
			return
		}
		writeResult(w, doc, err)
		return
	}

	if len(parts) == 2 {
		switch parts[1] {
		case "receipt":
			fmtStr := r.URL.Query().Get("format")
			data, ct, err := s.Hub.Engine.RenderReceipt(r.Context(), tid, docID, fmtStr)
			if err != nil {
				writeJSONError(w, http.StatusBadRequest, err.Error())
				return
			}
			w.Header().Set("Content-Type", ct)
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(data)
			return
		case "qr":
			doc, err := s.Hub.Store.GetDocument(r.Context(), tid, docID)
			if err != nil {
				writeJSONError(w, http.StatusNotFound, "invoice not found")
				return
			}
			if doc.Evidence.VerificationURL == "" {
				writeJSONError(w, http.StatusConflict, "invoice has no KRA verification QR URL yet")
				return
			}
			if r.URL.Query().Get("format") == "svg" {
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
		case "retry":
			if r.Method != http.MethodPost || !s.authorizeMutation(w, r) {
				return
			}
			res, err := s.Hub.Engine.RetryDocument(r.Context(), tid, docID)
			writeResult(w, res, err)
			return
		case "reconcile":
			if r.Method != http.MethodPost || !s.authorizeMutation(w, r) {
				return
			}
			var dec engine.ReconcileDecision
			if !s.decodeJSON(w, r, &dec) {
				return
			}
			dec.DocumentID = docID
			res, err := s.Hub.Engine.ReconcileDocument(r.Context(), dec)
			writeResult(w, res, err)
			return
		}
	}
	s.handleNotFound(w, r)
}

func (s *Server) handleCreditNotes(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSONError(w, http.StatusMethodNotAllowed, "use POST")
		return
	}
	var req engine.CreditNoteRequest
	if !s.decodeJSON(w, r, &req) {
		return
	}
	res, err := s.Hub.Engine.IssueCreditNote(r.Context(), req)
	writeResult(w, res, err)
}

func (s *Server) handleVATReturn(w http.ResponseWriter, r *http.Request) {
	rep, err := s.Hub.Engine.VATReturnSummary(r.Context(), s.tenant(r), nil, nil)
	writeResult(w, rep, err)
}

func (s *Server) sellerReq(r *http.Request) (string, string, string) {
	tid := s.tenant(r)
	if sel, err := s.Hub.Store.GetSeller(r.Context(), tid); err == nil {
		return sel.TIN, sel.BranchID, "20260101000000"
	}
	return s.Hub.Config.TIN, s.Hub.Config.BranchID, "20260101000000"
}

func (s *Server) handleOSCUCodeList(w http.ResponseWriter, r *http.Request) {
	tin, bhf, dt := s.sellerReq(r)
	res, err := s.Hub.OSCU.SelectCodeList(r.Context(), &oscu.LastReqRequest{TIN: tin, BranchID: bhf, LastReqDt: dt})
	writeResult(w, res, err)
}

func (s *Server) handleOSCUItemClasses(w http.ResponseWriter, r *http.Request) {
	tin, bhf, dt := s.sellerReq(r)
	res, err := s.Hub.OSCU.SelectItemClsList(r.Context(), &oscu.LastReqRequest{TIN: tin, BranchID: bhf, LastReqDt: dt})
	writeResult(w, res, err)
}

func (s *Server) handleOSCUBranches(w http.ResponseWriter, r *http.Request) {
	tin, bhf, dt := s.sellerReq(r)
	res, err := s.Hub.OSCU.SelectBhfList(r.Context(), &oscu.LastReqRequest{TIN: tin, BranchID: bhf, LastReqDt: dt})
	writeResult(w, res, err)
}

func (s *Server) handleOSCUNotices(w http.ResponseWriter, r *http.Request) {
	tin, bhf, dt := s.sellerReq(r)
	res, err := s.Hub.OSCU.SelectNoticeList(r.Context(), &oscu.LastReqRequest{TIN: tin, BranchID: bhf, LastReqDt: dt})
	writeResult(w, res, err)
}

func (s *Server) handleOSCUCustomer(w http.ResponseWriter, r *http.Request) {
	tin, bhf, _ := s.sellerReq(r)
	custPIN := r.URL.Query().Get("pin")
	res, err := s.Hub.OSCU.SelectCustomer(r.Context(), &oscu.CustomerLookupRequest{TIN: tin, BranchID: bhf, CustomerPIN: custPIN})
	writeResult(w, res, err)
}

func (s *Server) handleOSCUBhfCustomer(w http.ResponseWriter, r *http.Request) {
	var req oscu.SaveBranchCustomerRequest
	if !s.decodeJSON(w, r, &req) {
		return
	}
	res, err := s.Hub.OSCU.SaveBhfCustomer(r.Context(), &req)
	writeResult(w, res, err)
}

func (s *Server) handleOSCUBhfUser(w http.ResponseWriter, r *http.Request) {
	var req oscu.SaveBranchUserRequest
	if !s.decodeJSON(w, r, &req) {
		return
	}
	res, err := s.Hub.OSCU.SaveBhfUser(r.Context(), &req)
	writeResult(w, res, err)
}

func (s *Server) handleOSCUBhfInsurance(w http.ResponseWriter, r *http.Request) {
	var req oscu.SaveBranchInsuranceRequest
	if !s.decodeJSON(w, r, &req) {
		return
	}
	res, err := s.Hub.OSCU.SaveBhfInsurance(r.Context(), &req)
	writeResult(w, res, err)
}

func (s *Server) handleOSCUItems(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		tin, bhf, dt := s.sellerReq(r)
		res, err := s.Hub.OSCU.SelectItemList(r.Context(), &oscu.LastReqRequest{TIN: tin, BranchID: bhf, LastReqDt: dt})
		writeResult(w, res, err)
		return
	}
	if r.Method != http.MethodPost || !s.authorizeMutation(w, r) {
		return
	}
	var req oscu.SaveItemRequest
	if !s.decodeJSON(w, r, &req) {
		return
	}
	res, err := s.Hub.Engine.RegisterItem(r.Context(), s.tenant(r), req)
	writeResult(w, res, err)
}

func (s *Server) handleOSCUComposition(w http.ResponseWriter, r *http.Request) {
	var req oscu.SaveItemCompositionRequest
	if !s.decodeJSON(w, r, &req) {
		return
	}
	res, err := s.Hub.OSCU.SaveItemComposition(r.Context(), &req)
	writeResult(w, res, err)
}

func (s *Server) handleOSCUImports(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		tin, bhf, dt := s.sellerReq(r)
		res, err := s.Hub.OSCU.SelectImportItemList(r.Context(), &oscu.LastReqRequest{TIN: tin, BranchID: bhf, LastReqDt: dt})
		writeResult(w, res, err)
		return
	}
	if r.Method != http.MethodPost || !s.authorizeMutation(w, r) {
		return
	}
	var req oscu.UpdateImportItemRequest
	if !s.decodeJSON(w, r, &req) {
		return
	}
	res, err := s.Hub.OSCU.UpdateImportItem(r.Context(), &req)
	writeResult(w, res, err)
}

func (s *Server) handleOSCUPurchases(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		tin, bhf, dt := s.sellerReq(r)
		res, err := s.Hub.OSCU.SelectTrnsPurchaseSalesList(r.Context(), &oscu.LastReqRequest{TIN: tin, BranchID: bhf, LastReqDt: dt})
		writeResult(w, res, err)
		return
	}
	if r.Method != http.MethodPost || !s.authorizeMutation(w, r) {
		return
	}
	var req oscu.InsertPurchaseRequest
	if !s.decodeJSON(w, r, &req) {
		return
	}
	res, err := s.Hub.Engine.RecordPurchase(r.Context(), s.tenant(r), req)
	writeResult(w, res, err)
}

func (s *Server) handleOSCUStockIO(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		tin, bhf, dt := s.sellerReq(r)
		res, err := s.Hub.OSCU.SelectStockMoveList(r.Context(), &oscu.LastReqRequest{TIN: tin, BranchID: bhf, LastReqDt: dt})
		writeResult(w, res, err)
		return
	}
	if r.Method != http.MethodPost || !s.authorizeMutation(w, r) {
		return
	}
	var req oscu.InsertStockIORequest
	if !s.decodeJSON(w, r, &req) {
		return
	}
	res, err := s.Hub.Engine.RecordStockIO(r.Context(), s.tenant(r), req)
	writeResult(w, res, err)
}

func (s *Server) handleOSCUStockMaster(w http.ResponseWriter, r *http.Request) {
	var req oscu.SaveStockMasterRequest
	if !s.decodeJSON(w, r, &req) {
		return
	}
	res, err := s.Hub.OSCU.SaveStockMaster(r.Context(), &req)
	writeResult(w, res, err)
}

func (s *Server) handleWebhook(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSONError(w, http.StatusMethodNotAllowed, "use POST")
		return
	}
	defer r.Body.Close()
	body, err := io.ReadAll(io.LimitReader(r.Body, s.opts.MaxRequestBodyBytes+1))
	if err != nil || int64(len(body)) > s.opts.MaxRequestBodyBytes {
		writeJSONError(w, http.StatusBadRequest, "invalid webhook body")
		return
	}
	sig := r.Header.Get("X-KTC-Signature")
	if sig == "" {
		sig = r.Header.Get("X-KRA-Signature")
	}
	err = s.Hub.Engine.ProcessInboundCallback(r.Context(), s.tenant(r), body, sig)
	if errors.Is(err, engine.ErrWebhookNotConfigured) {
		writeJSONError(w, http.StatusServiceUnavailable, err.Error())
		return
	}
	if errors.Is(err, engine.ErrInvalidWebhookSig) {
		writeJSONError(w, http.StatusUnauthorized, err.Error())
		return
	}
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "accepted"})
}

func (s *Server) handleAuditList(w http.ResponseWriter, r *http.Request) {
	list, err := s.Hub.Audit.List(r.Context(), store.Filter{TenantID: s.tenant(r), Limit: 200})
	writeResult(w, map[string]any{"entries": list}, err)
}

func (s *Server) handleAuditVerify(w http.ResponseWriter, r *http.Request) {
	ver, err := s.Hub.Audit.VerifyChain(r.Context(), s.tenant(r))
	writeResult(w, ver, err)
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

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeJSONError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}
