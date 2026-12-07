// Package routes defines canonical HTTP endpoints, prefix validation, category lookup,
// and Levenshtein-based smart 404 suggestions.
package routes

import (
	"fmt"
	"strings"

	"github.com/villefridus-ii-gitau/kenya-tax-compliance/internal/fuzzy"
)

const (
	PathHealth           = "/health"
	PathRoutes           = "/v1/routes"
	PathReadiness        = "/v1/readiness"
	PathVerifyRun        = "/v1/verify/run"
	PathTaxCalculate     = "/v1/tax/calculate"
	PathTaxInvoiceCalc   = "/v1/tax/calculate-invoice"
	PathTaxSuggest       = "/v1/tax/suggest"
	PathTaxGuide         = "/v1/tax/guide"
	PathTaxSchedules     = "/v1/tax/schedules"
	PathTaxStatutory     = "/v1/tax/statutory"
	PathSellers          = "/v1/sellers"
	PathDeviceInit       = "/v1/oscu/init"
	PathInvoices         = "/v1/invoices"
	PathCreditNotes      = "/v1/credit-notes"
	PathVATReturn        = "/v1/reports/vat-return"
	PathOSCUCodeList     = "/v1/oscu/code-list"
	PathOSCUItemClasses  = "/v1/oscu/item-classes"
	PathOSCUBranches     = "/v1/oscu/branches"
	PathOSCUNotices      = "/v1/oscu/notices"
	PathOSCUCustomer     = "/v1/oscu/customer"
	PathOSCUBhfCustomer  = "/v1/oscu/branch-customer"
	PathOSCUBhfUser      = "/v1/oscu/branch-user"
	PathOSCUBhfInsurance = "/v1/oscu/branch-insurance"
	PathOSCUItems        = "/v1/oscu/items"
	PathOSCUComposition  = "/v1/oscu/item-composition"
	PathOSCUImports      = "/v1/oscu/imports"
	PathOSCUPurchases    = "/v1/oscu/purchases"
	PathOSCUStockIO      = "/v1/oscu/stock-io"
	PathOSCUStockMaster  = "/v1/oscu/stock-master"
	PathWebhookKRAOSCU   = "/v1/webhooks/kra/oscu"
	PathAudit            = "/v1/audit"
	PathAuditVerify      = "/v1/audit/verify"
	PathUI               = "/ui/"
)

// RouteSpec describes one HTTP endpoint.
type RouteSpec struct {
	ID          string `json:"id"`
	Category    string `json:"category"`
	Method      string `json:"method"`
	Path        string `json:"path"`
	Description string `json:"description"`
}

var registry = []RouteSpec{
	{ID: "system.health", Category: "system", Method: "GET", Path: PathHealth, Description: "Service health and active DB/OSCU driver info"},
	{ID: "system.routes", Category: "system", Method: "GET", Path: PathRoutes, Description: "List all canonical API routes"},
	{ID: "system.readiness", Category: "system", Method: "GET", Path: PathReadiness, Description: "Fiscal seller, device, and document readiness"},
	{ID: "system.verify", Category: "system", Method: "POST", Path: PathVerifyRun, Description: "Execute live end-to-end tax, OSCU, receipt, and audit verification"},
	{ID: "tax.calculate", Category: "tax", Method: "POST", Path: PathTaxCalculate, Description: "Calculate Kenyan taxes from a single price + tax type"},
	{ID: "tax.calculate_invoice", Category: "tax", Method: "POST", Path: PathTaxInvoiceCalc, Description: "Calculate multi-line invoice totals and A-E Tax Summary"},
	{ID: "tax.suggest", Category: "tax", Method: "GET", Path: PathTaxSuggest, Description: "Suggest KRA VAT category (A-E), schedule, and levies for an item/service"},
	{ID: "tax.guide", Category: "tax", Method: "GET", Path: PathTaxGuide, Description: "Get plain-English documentation for all Kenyan statutory taxes"},
	{ID: "tax.schedules", Category: "tax", Method: "GET", Path: PathTaxSchedules, Description: "List VAT Exempt (A), Standard (B), Zero-Rated (C), Non-VAT (D), Reduced (E) items"},
	{ID: "tax.statutory", Category: "tax", Method: "POST", Path: PathTaxStatutory, Description: "Calculate statutory taxes, including dated payroll, corporation tax, and betting and gaming deposit excise"},
	{ID: "fiscal.sellers", Category: "fiscal", Method: "POST", Path: PathSellers, Description: "Configure seller KRA PIN, branch, and device serial"},
	{ID: "fiscal.init", Category: "fiscal", Method: "POST", Path: PathDeviceInit, Description: "Initialize OSCU device via /selectInitOsdcInfo"},
	{ID: "fiscal.invoices", Category: "fiscal", Method: "GET/POST", Path: PathInvoices, Description: "Create or list KRA fiscal invoices; render /v1/invoices/{id}/receipt"},
	{ID: "fiscal.credit_notes", Category: "fiscal", Method: "POST", Path: PathCreditNotes, Description: "Issue a KRA Credit Note linked to an accepted invoice"},
	{ID: "reports.vat_return", Category: "reports", Method: "GET", Path: PathVATReturn, Description: "Compute iTax VAT3 return summary (Output VAT - Input VAT)"},
	{ID: "oscu.code_list", Category: "oscu", Method: "GET", Path: PathOSCUCodeList, Description: "Sync KRA OSCU reference code lists (/selectCodeList)"},
	{ID: "oscu.item_classes", Category: "oscu", Method: "GET", Path: PathOSCUItemClasses, Description: "Sync KRA UNSPSC item classifications (/selectItemClsList)"},
	{ID: "oscu.branches", Category: "oscu", Method: "GET", Path: PathOSCUBranches, Description: "List registered KRA branches (/selectBhfList)"},
	{ID: "oscu.notices", Category: "oscu", Method: "GET", Path: PathOSCUNotices, Description: "List KRA taxpayer notices (/selectNoticeList)"},
	{ID: "oscu.customer", Category: "oscu", Method: "GET", Path: PathOSCUCustomer, Description: "Verify taxpayer/customer PIN (/selectCustomer)"},
	{ID: "oscu.bhf_customer", Category: "oscu", Method: "POST", Path: PathOSCUBhfCustomer, Description: "Register branch customer (/saveBhfCustomer)"},
	{ID: "oscu.bhf_user", Category: "oscu", Method: "POST", Path: PathOSCUBhfUser, Description: "Register branch user (/saveBhfUser)"},
	{ID: "oscu.bhf_insurance", Category: "oscu", Method: "POST", Path: PathOSCUBhfInsurance, Description: "Register branch insurance (/saveBhfInsurance)"},
	{ID: "oscu.items", Category: "oscu", Method: "GET/POST", Path: PathOSCUItems, Description: "List or register KRA items (/selectItemList, /saveItem)"},
	{ID: "oscu.item_comp", Category: "oscu", Method: "POST", Path: PathOSCUComposition, Description: "Save item BOM composition (/saveItemComposition)"},
	{ID: "oscu.imports", Category: "oscu", Method: "GET/POST", Path: PathOSCUImports, Description: "List or update customs import items (/selectImportItemList, /updateImportItem)"},
	{ID: "oscu.purchases", Category: "oscu", Method: "GET/POST", Path: PathOSCUPurchases, Description: "List or record supplier purchases (/selectTrnsPurchaseSalesList, /insertTrnsPurchase)"},
	{ID: "oscu.stock_io", Category: "oscu", Method: "GET/POST", Path: PathOSCUStockIO, Description: "List or submit stock IO movements (/selectStockMoveList, /insertStockIO)"},
	{ID: "oscu.stock_master", Category: "oscu", Method: "POST", Path: PathOSCUStockMaster, Description: "Update master stock levels (/saveStockMaster)"},
	{ID: "webhooks.kra_oscu", Category: "webhooks", Method: "POST", Path: PathWebhookKRAOSCU, Description: "Ingest HMAC-verified KRA OSCU callback"},
	{ID: "audit.list", Category: "audit", Method: "GET", Path: PathAudit, Description: "List redacted financial & fiscal audit trail"},
	{ID: "audit.verify", Category: "audit", Method: "GET", Path: PathAuditVerify, Description: "Verify SHA-256 audit hash chain integrity"},
	{ID: "ui.studio", Category: "ui", Method: "GET", Path: PathUI, Description: "Embedded Kenya Tax Compliance Studio UI"},
}

// AllRoutes returns a copy of all registered API routes.
func AllRoutes() []RouteSpec {
	out := make([]RouteSpec, len(registry))
	copy(out, registry)
	return out
}

var categoryAliases = map[string]string{
	"tax": "tax", "taxes": "tax", "taxation": "tax",
	"fiscal": "fiscal", "invoices": "fiscal", "invoice": "fiscal",
	"oscu": "oscu", "etims": "oscu", "kra": "oscu",
	"system": "system", "health": "system",
	"report": "reports", "reports": "reports", "vatreturn": "reports",
	"webhook": "webhooks", "webhooks": "webhooks", "callbacks": "webhooks",
	"audit": "audit",
	"ui":    "ui", "studio": "ui",
}

var categoryNames = []string{"system", "tax", "fiscal", "reports", "oscu", "webhooks", "audit", "ui"}

// ResolveCategory filters routes by category (empty returns all).
// Common spellings ("taxes", "webhook", "etims", "studio") and one-edit
// misspellings resolve; unknown categories suggest the closest match.
func ResolveCategory(cat string) ([]RouteSpec, error) {
	c := strings.ToLower(strings.TrimSpace(cat))
	if c == "" {
		return AllRoutes(), nil
	}
	if alias, ok := categoryAliases[c]; ok {
		c = alias
	} else if best, _, ok := fuzzy.Closest(c, categoryNames, 1); ok {
		c = best
	}
	var out []RouteSpec
	for _, r := range registry {
		if r.Category == c {
			out = append(out, r)
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("unknown route category %q (available: system, tax, fiscal, reports, oscu, webhooks, audit, ui)%s",
			cat, fuzzy.DidYouMean(cat, categoryNames))
	}
	return out, nil
}

// SuggestRoute returns up to 3 closest matching route paths for a 404 path.
func SuggestRoute(path string) []string {
	p := strings.ToLower(strings.TrimSpace(path))
	if len(p) > 256 {
		return nil
	}
	best := make([]RouteSpec, 0, 3)
	bestDist := make([]int, 0, 3)
	for _, r := range registry {
		d := levenshtein(p, strings.ToLower(r.Path))
		if len(best) < 3 {
			best = append(best, r)
			bestDist = append(bestDist, d)
			continue
		}
		maxIdx := 0
		for i := 1; i < len(bestDist); i++ {
			if bestDist[i] > bestDist[maxIdx] {
				maxIdx = i
			}
		}
		if d < bestDist[maxIdx] {
			best[maxIdx] = r
			bestDist[maxIdx] = d
		}
	}
	out := make([]string, len(best))
	for i, r := range best {
		out[i] = r.Method + " " + r.Path
	}
	return out
}

// ValidatePrefix ensures a mount prefix is safe.
func ValidatePrefix(prefix string) error {
	p := strings.TrimSpace(prefix)
	if p == "" || p == "/" {
		return nil
	}
	if !strings.HasPrefix(p, "/") {
		return fmt.Errorf("mount prefix %q must start with '/'", prefix)
	}
	if strings.ContainsAny(p, " \t\r\n?#%{}\\") || strings.Contains(p, "//") {
		return fmt.Errorf("mount prefix %q contains invalid characters", prefix)
	}
	for _, segment := range strings.Split(p, "/") {
		if segment == "." || segment == ".." {
			return fmt.Errorf("mount prefix %q contains a path traversal segment", prefix)
		}
	}
	return nil
}

// NormalizePrefix normalizes a mount prefix ("" for root, or "/prefix" without trailing slash).
func NormalizePrefix(prefix string) string {
	p := strings.TrimSpace(prefix)
	p = strings.TrimRight(p, "/")
	return p
}

func levenshtein(a, b string) int {
	ra, rb := []rune(a), []rune(b)
	la, lb := len(ra), len(rb)
	dp := make([]int, lb+1)
	for j := 0; j <= lb; j++ {
		dp[j] = j
	}
	for i := 1; i <= la; i++ {
		prev := dp[0]
		dp[0] = i
		for j := 1; j <= lb; j++ {
			cur := dp[j]
			cost := 0
			if ra[i-1] != rb[j-1] {
				cost = 1
			}
			m := dp[j] + 1
			if dp[j-1]+1 < m {
				m = dp[j-1] + 1
			}
			if prev+cost < m {
				m = prev + cost
			}
			dp[j] = m
			prev = cur
		}
	}
	return dp[lb]
}
