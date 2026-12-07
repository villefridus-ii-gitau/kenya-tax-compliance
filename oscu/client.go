package oscu

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"reflect"
	"strconv"
	"strings"
	"time"

	"github.com/villefridus-ii-gitau/kenya-tax-compliance/internal/httpguard"
	"github.com/villefridus-ii-gitau/kenya-tax-compliance/tax"
)

const (
	defaultHTTPTimeout    = 15 * time.Second
	maxHTTPTimeout        = 60 * time.Second
	defaultMaxRequestSize = 1 << 20 // 1 MiB
	defaultMaxRespSize    = 2 << 20 // 2 MiB
)

var (
	ErrTransportInactive = errors.New("OSCU HTTP transport is not active")
	ErrMissingCmcKey     = errors.New("OSCU communication key is required")
	ErrProvider          = errors.New("OSCU provider request failed")
)

// Transport defines the complete KRA eTIMS OSCU v2.0 client contract (all 21 endpoints).
type Transport interface {
	Name() string
	Environment() Environment
	EvidenceSource() EvidenceSource
	Available() bool

	SelectInitOsdcInfo(ctx context.Context, req *InitOsdcRequest) (*InitOsdcResponse, error)
	SelectCodeList(ctx context.Context, req *LastReqRequest) (*CodeListResponse, error)
	SelectItemClsList(ctx context.Context, req *LastReqRequest) (*ItemClassListResponse, error)
	SelectBhfList(ctx context.Context, req *LastReqRequest) (*BranchListResponse, error)
	SelectNoticeList(ctx context.Context, req *LastReqRequest) (*NoticeListResponse, error)
	SelectCustomer(ctx context.Context, req *CustomerLookupRequest) (*CustomerLookupResponse, error)

	SaveBhfCustomer(ctx context.Context, req *SaveBranchCustomerRequest) (*BaseResponse, error)
	SaveBhfUser(ctx context.Context, req *SaveBranchUserRequest) (*BaseResponse, error)
	SaveBhfInsurance(ctx context.Context, req *SaveBranchInsuranceRequest) (*BaseResponse, error)

	SaveItem(ctx context.Context, req *SaveItemRequest) (*BaseResponse, error)
	SelectItemList(ctx context.Context, req *LastReqRequest) (*ItemListResponse, error)
	SaveItemComposition(ctx context.Context, req *SaveItemCompositionRequest) (*BaseResponse, error)
	SelectImportItemList(ctx context.Context, req *LastReqRequest) (*ImportItemListResponse, error)
	UpdateImportItem(ctx context.Context, req *UpdateImportItemRequest) (*BaseResponse, error)

	SaveTrnsSalesOsdc(ctx context.Context, req *SaveSaleRequest) (*SaveSaleResponse, error)
	SelectTrnsSalesList(ctx context.Context, req *LastReqRequest) (*SalesListResponse, error)
	QuerySaleRecovery(ctx context.Context, invoiceNumber int64) (*QuerySaleResponse, error)

	SelectTrnsPurchaseSalesList(ctx context.Context, req *LastReqRequest) (*PurchaseSalesListResponse, error)
	InsertTrnsPurchase(ctx context.Context, req *InsertPurchaseRequest) (*BaseResponse, error)

	SelectStockMoveList(ctx context.Context, req *LastReqRequest) (*StockMoveListResponse, error)
	InsertStockIO(ctx context.Context, req *InsertStockIORequest) (*BaseResponse, error)
	SaveStockMaster(ctx context.Context, req *SaveStockMasterRequest) (*BaseResponse, error)
}

// ClientConfig configures HTTPClient.
type ClientConfig struct {
	Environment          Environment
	BaseURL              string
	TIN                  string
	BranchID             string
	DeviceSerial         string
	CmcKey               string
	SendCmcKeyInBody     bool
	HTTPTimeout          time.Duration
	MaxRequestBytes      int64
	MaxResponseBytes     int64
	RecoveryQueryEnabled bool
	HTTPTransport        http.RoundTripper
}

// HTTPClient is a hardened KRA OSCU v2.0 HTTP/JSON client.
// Redirects are refused, TLS 1.2+ is enforced, responses are size-bounded,
// cmcKey is injected in headers at send time only, and sales are never blindly retried.
type HTTPClient struct {
	cfg        ClientConfig
	httpClient *http.Client
	baseURL    string
	configErr  error
}

// NewHTTPClient creates a hardened HTTPClient for Sandbox, Production, or Disabled mode.
// Environment spellings are normalized ("production", "prod", "Sandbox");
// an unrecognized value is reported by ConfigError instead of silently
// disabling the transport. Identity fields are trimmed of copy-paste
// whitespace so headers cannot carry stray spaces.
func NewHTTPClient(cfg ClientConfig) *HTTPClient {
	cfg.TIN = strings.TrimSpace(cfg.TIN)
	cfg.BranchID = strings.TrimSpace(cfg.BranchID)
	cfg.DeviceSerial = strings.TrimSpace(cfg.DeviceSerial)
	cfg.CmcKey = strings.TrimSpace(cfg.CmcKey)
	envErr := error(nil)
	if cfg.Environment == "" {
		cfg.Environment = EnvDisabled
	} else if norm, err := NormalizeEnvironment(string(cfg.Environment)); err != nil {
		envErr = err
	} else {
		cfg.Environment = norm
	}
	if cfg.HTTPTimeout <= 0 || cfg.HTTPTimeout > maxHTTPTimeout {
		cfg.HTTPTimeout = defaultHTTPTimeout
	}
	if cfg.MaxRequestBytes <= 0 {
		cfg.MaxRequestBytes = defaultMaxRequestSize
	}
	if cfg.MaxResponseBytes <= 0 {
		cfg.MaxResponseBytes = defaultMaxRespSize
	}
	baseURL := strings.TrimSpace(cfg.BaseURL)
	if baseURL == "" {
		switch cfg.Environment {
		case EnvSandbox:
			baseURL = SandboxBaseURL
		case EnvProduction:
			baseURL = ProductionBaseURL
		}
	}

	client := &HTTPClient{cfg: cfg, httpClient: httpguard.Client(cfg.HTTPTimeout, cfg.HTTPTransport), configErr: envErr}
	if envErr == nil {
		switch cfg.Environment {
		case EnvDisabled:
		case EnvSandbox, EnvProduction:
			u, err := httpguard.Endpoint(baseURL, cfg.Environment == EnvSandbox)
			if err != nil {
				client.configErr = fmt.Errorf("invalid OSCU base URL: %w", err)
			} else if u.ForceQuery || u.RawQuery != "" {
				client.configErr = errors.New("OSCU base URL cannot contain a query")
			} else {
				client.baseURL = strings.TrimRight(u.String(), "/")
			}
		case EnvLocal:
			client.configErr = errors.New("OSCU HTTP transport does not run in LOCAL mode; use the simulator transport for local fixtures (see oscu.NewSimulator)")
		}
	}
	return client
}

// ConfigError reports invalid transport configuration before the first request.
func (c *HTTPClient) ConfigError() error {
	if c == nil {
		return errors.New("OSCU HTTP client is not initialized")
	}
	return c.configErr
}

// SubmissionReady checks local configuration without making a network request.
func (c *HTTPClient) SubmissionReady() error {
	if c == nil {
		return errors.New("OSCU HTTP client is not initialized")
	}
	return c.checkReady(true)
}

func (c *HTTPClient) Name() string { return "KRA_ETIMS_OSCU_HTTP" }
func (c *HTTPClient) Environment() Environment {
	if c == nil {
		return EnvDisabled
	}
	return c.cfg.Environment
}
func (c *HTTPClient) EvidenceSource() EvidenceSource {
	if c == nil {
		return EvidenceNone
	}
	switch c.cfg.Environment {
	case EnvSandbox:
		return EvidenceSandbox
	case EnvProduction:
		return EvidenceProvider
	default:
		return EvidenceNone
	}
}
func (c *HTTPClient) Available() bool {
	if c == nil {
		return false
	}
	return (c.cfg.Environment == EnvSandbox || c.cfg.Environment == EnvProduction) && c.baseURL != ""
}

func (c *HTTPClient) SelectInitOsdcInfo(ctx context.Context, req *InitOsdcRequest) (*InitOsdcResponse, error) {
	var resp InitOsdcResponse
	if err := c.post(ctx, PathSelectInitOsdcInfo, false, req, &resp, false); err != nil {
		return nil, err
	}
	return &resp, nil
}

func (c *HTTPClient) SelectCodeList(ctx context.Context, req *LastReqRequest) (*CodeListResponse, error) {
	var resp CodeListResponse
	if err := c.post(ctx, PathSelectCodeList, true, req, &resp, true); err != nil {
		return nil, err
	}
	return &resp, nil
}

func (c *HTTPClient) SelectItemClsList(ctx context.Context, req *LastReqRequest) (*ItemClassListResponse, error) {
	var resp ItemClassListResponse
	if err := c.post(ctx, PathSelectItemClsList, true, req, &resp, true); err != nil {
		return nil, err
	}
	return &resp, nil
}

func (c *HTTPClient) SelectBhfList(ctx context.Context, req *LastReqRequest) (*BranchListResponse, error) {
	var resp BranchListResponse
	if err := c.post(ctx, PathSelectBhfList, true, req, &resp, true); err != nil {
		return nil, err
	}
	return &resp, nil
}

func (c *HTTPClient) SelectNoticeList(ctx context.Context, req *LastReqRequest) (*NoticeListResponse, error) {
	var resp NoticeListResponse
	if err := c.post(ctx, PathSelectNoticeList, true, req, &resp, true); err != nil {
		return nil, err
	}
	return &resp, nil
}

func (c *HTTPClient) SelectCustomer(ctx context.Context, req *CustomerLookupRequest) (*CustomerLookupResponse, error) {
	var resp CustomerLookupResponse
	if err := c.post(ctx, PathSelectCustomer, true, req, &resp, true); err != nil {
		return nil, err
	}
	return &resp, nil
}

func (c *HTTPClient) SaveBhfCustomer(ctx context.Context, req *SaveBranchCustomerRequest) (*BaseResponse, error) {
	var resp BaseResponse
	if err := c.post(ctx, PathSaveBhfCustomer, true, req, &resp, false); err != nil {
		return nil, err
	}
	return &resp, nil
}

func (c *HTTPClient) SaveBhfUser(ctx context.Context, req *SaveBranchUserRequest) (*BaseResponse, error) {
	var resp BaseResponse
	if err := c.post(ctx, PathSaveBhfUser, true, req, &resp, false); err != nil {
		return nil, err
	}
	return &resp, nil
}

func (c *HTTPClient) SaveBhfInsurance(ctx context.Context, req *SaveBranchInsuranceRequest) (*BaseResponse, error) {
	var resp BaseResponse
	if err := c.post(ctx, PathSaveBhfInsurance, true, req, &resp, false); err != nil {
		return nil, err
	}
	return &resp, nil
}

func (c *HTTPClient) SaveItem(ctx context.Context, req *SaveItemRequest) (*BaseResponse, error) {
	var resp BaseResponse
	if err := c.post(ctx, PathSaveItem, true, req, &resp, false); err != nil {
		return nil, err
	}
	return &resp, nil
}

func (c *HTTPClient) SelectItemList(ctx context.Context, req *LastReqRequest) (*ItemListResponse, error) {
	var resp ItemListResponse
	if err := c.post(ctx, PathSelectItemList, true, req, &resp, true); err != nil {
		return nil, err
	}
	return &resp, nil
}

func (c *HTTPClient) SaveItemComposition(ctx context.Context, req *SaveItemCompositionRequest) (*BaseResponse, error) {
	var resp BaseResponse
	if err := c.post(ctx, PathSaveItemComposition, true, req, &resp, false); err != nil {
		return nil, err
	}
	return &resp, nil
}

func (c *HTTPClient) SelectImportItemList(ctx context.Context, req *LastReqRequest) (*ImportItemListResponse, error) {
	var resp ImportItemListResponse
	if err := c.post(ctx, PathSelectImportItemList, true, req, &resp, true); err != nil {
		return nil, err
	}
	return &resp, nil
}

func (c *HTTPClient) UpdateImportItem(ctx context.Context, req *UpdateImportItemRequest) (*BaseResponse, error) {
	var resp BaseResponse
	if err := c.post(ctx, PathUpdateImportItem, true, req, &resp, false); err != nil {
		return nil, err
	}
	return &resp, nil
}

func (c *HTTPClient) SaveTrnsSalesOsdc(ctx context.Context, req *SaveSaleRequest) (*SaveSaleResponse, error) {
	if req == nil {
		return nil, errors.New("sale request is nil")
	}
	payload := *req
	payload.CmcKey = ""
	var resp SaveSaleResponse
	if err := c.post(ctx, PathSaveTrnsSalesOsdc, true, &payload, &resp, false); err != nil {
		return nil, err
	}
	return &resp, nil
}

func (c *HTTPClient) SelectTrnsSalesList(ctx context.Context, req *LastReqRequest) (*SalesListResponse, error) {
	var resp SalesListResponse
	if err := c.post(ctx, PathSelectTrnsSalesList, true, req, &resp, true); err != nil {
		return nil, err
	}
	for i := range resp.Data.SaleList {
		resp.Data.SaleList[i].CmcKey = ""
	}
	return &resp, nil
}

func (c *HTTPClient) QuerySaleRecovery(ctx context.Context, invoiceNumber int64) (*QuerySaleResponse, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if c == nil {
		return nil, errors.New("OSCU HTTP client is not initialized")
	}
	if !c.cfg.RecoveryQueryEnabled {
		return nil, errors.New("OSCU recovery query interface is disabled for this deployment")
	}
	if err := c.checkReady(true); err != nil {
		return nil, err
	}
	if invoiceNumber <= 0 {
		return nil, errors.New("invoice number must be positive")
	}
	endpoint := c.baseURL + PathSelectTrnsSalesOsdc + "?invcNo=" + url.QueryEscape(strconv.FormatInt(invoiceNumber, 10))
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	c.setHeaders(httpReq, true)
	var resp QuerySaleResponse
	if err := c.do(httpReq, &resp); err != nil {
		return nil, err
	}
	if err := checkResult(PathSelectTrnsSalesOsdc, &resp, true); err != nil {
		return nil, err
	}
	return &resp, nil
}

func (c *HTTPClient) SelectTrnsPurchaseSalesList(ctx context.Context, req *LastReqRequest) (*PurchaseSalesListResponse, error) {
	var resp PurchaseSalesListResponse
	if err := c.post(ctx, PathSelectTrnsPurchaseSalesList, true, req, &resp, true); err != nil {
		return nil, err
	}
	return &resp, nil
}

func (c *HTTPClient) InsertTrnsPurchase(ctx context.Context, req *InsertPurchaseRequest) (*BaseResponse, error) {
	var resp BaseResponse
	if err := c.post(ctx, PathInsertTrnsPurchase, true, req, &resp, false); err != nil {
		return nil, err
	}
	return &resp, nil
}

func (c *HTTPClient) SelectStockMoveList(ctx context.Context, req *LastReqRequest) (*StockMoveListResponse, error) {
	var resp StockMoveListResponse
	if err := c.post(ctx, PathSelectStockMoveList, true, req, &resp, true); err != nil {
		return nil, err
	}
	return &resp, nil
}

func (c *HTTPClient) InsertStockIO(ctx context.Context, req *InsertStockIORequest) (*BaseResponse, error) {
	var resp BaseResponse
	if err := c.post(ctx, PathInsertStockIO, true, req, &resp, false); err != nil {
		return nil, err
	}
	return &resp, nil
}

func (c *HTTPClient) SaveStockMaster(ctx context.Context, req *SaveStockMasterRequest) (*BaseResponse, error) {
	var resp BaseResponse
	if err := c.post(ctx, PathSaveStockMaster, true, req, &resp, false); err != nil {
		return nil, err
	}
	return &resp, nil
}

func (c *HTTPClient) setHeaders(r *http.Request, includeCmcKey bool) {
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Accept", "application/json")
	if c.cfg.TIN != "" {
		r.Header.Set("tin", c.cfg.TIN)
	}
	if c.cfg.BranchID != "" {
		r.Header.Set("bhfId", c.cfg.BranchID)
	}
	if includeCmcKey && c.cfg.CmcKey != "" {
		r.Header.Set("cmcKey", c.cfg.CmcKey)
	}
}

type resultHeader interface {
	header() *BaseResponse
}

func (b *BaseResponse) header() *BaseResponse { return b }

func (c *HTTPClient) checkReady(needCmcKey bool) error {
	if c == nil {
		return errors.New("OSCU HTTP client is not initialized")
	}
	if c.configErr != nil {
		return c.configErr
	}
	if !c.Available() {
		return ErrTransportInactive
	}
	if needCmcKey && strings.TrimSpace(c.cfg.CmcKey) == "" {
		return ErrMissingCmcKey
	}
	return nil
}

func (c *HTTPClient) post(ctx context.Context, path string, needCmcKey bool, payload any, out resultHeader, allowNoData bool) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := c.checkReady(needCmcKey); err != nil {
		return err
	}
	// All typed requests are pointers, including typed nils in the transport API.
	if payload == nil || reflect.ValueOf(payload).IsNil() {
		return errors.New("OSCU request payload is nil")
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("encode OSCU %s: %w", path, err)
	}
	if needCmcKey && c.cfg.SendCmcKeyInBody {
		key, _ := json.Marshal(c.cfg.CmcKey)
		raw = append(raw[:len(raw)-1], `,"cmcKey":`...)
		raw = append(raw, key...)
		raw = append(raw, '}')
	}
	if int64(len(raw)) > c.cfg.MaxRequestBytes {
		return fmt.Errorf("OSCU %s request exceeds %d bytes", path, c.cfg.MaxRequestBytes)
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+path, bytes.NewReader(raw))
	if err != nil {
		return err
	}
	c.setHeaders(httpReq, needCmcKey)
	if err := c.do(httpReq, out); err != nil {
		return err
	}
	return checkResult(path, out, allowNoData)
}

func checkResult(path string, out resultHeader, allowNoData bool) error {
	header := out.header()
	code := header.ResultCode
	if len(code) != 3 || strings.IndexFunc(code, func(r rune) bool { return r < '0' || r > '9' }) >= 0 {
		return fmt.Errorf("%w: response is missing a valid result code", ErrProvider)
	}
	info := tax.LookupResultCode(code)
	// Provider messages can echo credentials and request content.
	header.ResultMsg = info.Meaning
	if code != ResultSuccess && !(allowNoData && code == ResultNoData) {
		if path == PathSaveTrnsSalesOsdc && !DefiniteSaleRejection(code) {
			return &UncertainSaleError{Code: code}
		}
		return &RejectionError{
			Endpoint: path,
			Code:     code,
			Message:  info.Meaning,
			Info:     info,
		}
	}
	return nil
}

// DefiniteSaleRejection identifies responses that fail before a sale can be recorded.
// Duplicate, registration, and server errors require reconciliation.
func DefiniteSaleRejection(code string) bool {
	switch code {
	case "900", "901", "903", "910", "912":
		return true
	default:
		return false
	}
}

func (c *HTTPClient) do(req *http.Request, out any) error {
	resp, err := c.httpClient.Do(req)
	if err != nil {
		if cause := req.Context().Err(); cause != nil {
			return fmt.Errorf("%w: %w", ErrProvider, cause)
		}
		return fmt.Errorf("%w: transport error", ErrProvider)
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("%w: HTTP status %d", ErrProvider, resp.StatusCode)
	}
	raw, err := httpguard.ReadBody(resp.Body, c.cfg.MaxResponseBytes)
	if err != nil {
		if errors.Is(err, httpguard.ErrResponseTooLarge) {
			return fmt.Errorf("%w: %w", ErrProvider, err)
		}
		return fmt.Errorf("%w: could not read response", ErrProvider)
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return fmt.Errorf("%w: invalid JSON response", ErrProvider)
	}
	return nil
}
