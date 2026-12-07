package tax

import (
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/villefridus-ii-gitau/kenya-tax-compliance/internal/fuzzy"
)

// TaxGuideEntry documents a Kenyan statutory tax head in plain English for developers and users.
type TaxGuideEntry struct {
	Code           string   `json:"code"`
	Name           string   `json:"name"`
	Category       string   `json:"category"`
	RateSummary    string   `json:"rate_summary"`
	Threshold      string   `json:"threshold"`
	LegalBasis     string   `json:"legal_basis"`
	FilingDeadline string   `json:"filing_deadline"`
	ETIMSRequired  bool     `json:"etims_required"`
	Summary        string   `json:"summary"`
	Examples       []string `json:"examples"`
}

// ScheduleItem represents a curated Kenyan VAT schedule example item or service.
type ScheduleItem struct {
	Name                string   `json:"name"`
	Category            string   `json:"category"`
	TaxType             TaxType  `json:"tax_type"`
	RatePercent         string   `json:"rate_percent"`
	InputVATRecoverable bool     `json:"input_vat_recoverable"`
	LegalSchedule       string   `json:"legal_schedule"`
	ItemClassHint       string   `json:"item_class_hint,omitempty"`
	ExtraLevies         []string `json:"extra_levies,omitempty"`
	Notes               string   `json:"notes"`
	Keywords            []string `json:"-"`
}

// TaxSuggestion is returned by SuggestTax for a natural-language product/service query.
type TaxSuggestion struct {
	Query               string   `json:"query"`
	TaxType             TaxType  `json:"tax_type"`
	TaxLabel            string   `json:"tax_label"`
	RatePercent         string   `json:"rate_percent"`
	InputVATRecoverable bool     `json:"input_vat_recoverable"`
	LegalSchedule       string   `json:"legal_schedule"`
	ItemClassHint       string   `json:"item_class_hint,omitempty"`
	ExtraLevies         []string `json:"extra_levies,omitempty"`
	Explanation         string   `json:"explanation"`
	Confidence          string   `json:"confidence"`
	Disclaimer          string   `json:"disclaimer"`
}

var taxGuides = []TaxGuideEntry{
	{
		Code:           "VAT",
		Name:           "Value Added Tax (VAT)",
		Category:       "Consumption Tax",
		RateSummary:    "16% general (B), 0% zero-rated (C), exempt (A), outside scope (D). Code E represents the historical 8% rate.",
		Threshold:      "KES 5,000,000 annual taxable turnover (mandatory); voluntary registration allowed; digital services have no threshold.",
		LegalBasis:     "VAT Act, 2013 (as amended by Finance Acts)",
		FilingDeadline: "20th day of the following month on KRA iTax (VAT3 return)",
		ETIMSRequired:  true,
		Summary:        "Output VAT collected on taxable sales minus Input VAT paid on business purchases. Only valid eTIMS tax invoices qualify for input VAT claims.",
		Examples:       []string{"SaaS/CPaaS subscriptions (16%, Code B)", "Exported coffee (0%, Code C)", "Unprocessed maize (0%, Code A)"},
	},
	{
		Code:           "WHT",
		Name:           "Withholding Tax (WHT)",
		Category:       "Income Tax Collection",
		RateSummary:    "Resident: 5% professional/management, 3% contractual, 10% rent, 5% dividends, 15% interest; Non-Resident: 20% professional, 30% rent, 15% dividends.",
		Threshold:      "Applies at payment/credit point (professional fees threshold KES 24,000/month for resident individuals).",
		LegalBasis:     "Income Tax Act (Cap 470), Section 35",
		FilingDeadline: "Remit within 5 working days after deduction",
		ETIMSRequired:  false,
		Summary:        "Payer deducts tax from qualifying supplier/contractor payments and remits directly to KRA, issuing a WHT certificate.",
		Examples:       []string{"Legal/IT consulting fee", "Construction contract", "Commercial rent"},
	},
	{
		Code:           "WHVAT",
		Name:           "Withholding VAT (WHVAT)",
		Category:       "VAT Collection",
		RateSummary:    "2% of taxable value withheld by appointed WHVAT agents (leaving 14% VAT paid to supplier).",
		Threshold:      "Applies when buyer is a KRA-appointed WHVAT agent (e.g. government ministries, large corporates, banks).",
		LegalBasis:     "VAT Act 2013, Section 42A",
		FilingDeadline: "20th day of the following month",
		ETIMSRequired:  true,
		Summary:        "Supplier still issues a full 16% eTIMS tax invoice; appointed buyer remits 2% directly to KRA and pays 14% VAT to supplier.",
		Examples:       []string{"B2G software supply", "Supplies to Tier-1 Kenyan banks"},
	},
	{
		Code:           "TOT",
		Name:           "Turnover Tax (TOT)",
		Category:       "SME Final Tax",
		RateSummary:    "1.5% of gross monthly sales",
		Threshold:      "Resident businesses with annual gross turnover > KES 1,000,000 and <= KES 25,000,000.",
		LegalBasis:     "Income Tax Act, Section 12C",
		FilingDeadline: "20th day of the following month",
		ETIMSRequired:  true,
		Summary:        "Simplified final tax on gross sales with no expense deductions. Excludes rental income, professional/management fees, and employment income.",
		Examples:       []string{"Retail shop", "Small hardware store", "Salon / kiosk"},
	},
	{
		Code:           "PAYE",
		Name:           "Pay As You Earn (PAYE) + NSSF + SHIF + Housing Levy",
		Category:       "Payroll Taxes",
		RateSummary:    "Graduated 10% to 35% PAYE; SHIF 2.75%; Affordable Housing Levy 1.5% (+1.5% employer); NSSF 6% (+6% employer); KES 2,400/mo Personal Relief.",
		Threshold:      "Applies to all employment income above the monthly tax-free threshold.",
		LegalBasis:     "Income Tax Act; SHIF Act; Affordable Housing Act; Tax Laws (Amendment) Act 2024",
		FilingDeadline: "9th day of the following month",
		ETIMSRequired:  false,
		Summary:        "Supply the payroll month to use the KES 72,000 Year 3 cap through January 2026 or the KES 108,000 Year 4 cap from February 2026.",
		Examples:       []string{"Monthly salaried staff", "Executive payroll"},
	},
	{
		Code:           "EXCISE",
		Name:           "Excise Duty",
		Category:       "Specific Consumption Tax",
		RateSummary:    "Rates depend on the excisable good or service. KRA's 2026 guidance applies 5% to betting and gaming deposits.",
		Threshold:      "Applies to excisable goods manufactured/imported or excisable services.",
		LegalBasis:     "Excise Duty Act, 2015",
		FilingDeadline: "20th day of the following month",
		ETIMSRequired:  true,
		Summary:        "Use the dated deposit calculation for betting and gaming. For other excisable items, supply the applicable rate or specific duty.",
		Examples:       []string{"Mobile money transfer fees", "Airtime and data", "Alcoholic drinks"},
	},
	{
		Code:           "TOURISM",
		Name:           "Catering & Tourism Development Levy (CTDL)",
		Category:       "Sector Levy",
		RateSummary:    "2% of gross hospitality/catering service charge (non-compounding with 16% VAT).",
		Threshold:      "Applies to scheduled hotels, restaurants, lodges, and tour operators.",
		LegalBasis:     "Tourism Act, 2011",
		FilingDeadline: "10th day of the following month (Tourism Fund)",
		ETIMSRequired:  true,
		Summary:        "2% levy collected on hospitality turnover alongside 16% VAT.",
		Examples:       []string{"Hotel accommodation", "Restaurant dining", "Safari packages"},
	},
	{
		Code:           "SEPT",
		Name:           "Significant Economic Presence Tax (SEPT)",
		Category:       "Digital Non-Resident Tax",
		RateSummary:    "3% effective rate on gross turnover (10% deemed profit taxed at 30%).",
		Threshold:      "Non-resident persons deriving income from Kenya via digital marketplaces.",
		LegalBasis:     "Income Tax Act (Tax Laws Amendment Act 2024, replacing DST)",
		FilingDeadline: "20th day of the following month",
		ETIMSRequired:  false,
		Summary:        "Replaced the 1.5% Digital Service Tax (DST) for non-resident digital platforms.",
		Examples:       []string{"Foreign SaaS/cloud marketplace", "International ride-hailing or streaming platform"},
	},
	{
		Code:           "MRI",
		Name:           "Monthly Rental Income (MRI)",
		Category:       "Property Tax",
		RateSummary:    "7.5% of gross residential rental income (final tax).",
		Threshold:      "Resident landlords earning KES 288,000 to KES 15,000,000 annually.",
		LegalBasis:     "Income Tax Act, Section 6A",
		FilingDeadline: "20th day of the following month",
		ETIMSRequired:  false,
		Summary:        "Simplified final tax on residential rent; commercial rent is taxed under normal income tax + 16% VAT if registered.",
		Examples:       []string{"Residential apartment landlord"},
	},
	{
		Code:           "IMPORT",
		Name:           "Customs Import Duties, IDF & RDL",
		Category:       "Border Taxes",
		RateSummary:    "Import Duty (0%-35% EAC CET), IDF 2.5%, RDL 2.0%, plus 16% Import VAT.",
		Threshold:      "Applies to all commercial imports cleared through Kenya Customs (iCMS).",
		LegalBasis:     "EACCMA; Miscellaneous Fees & Levies Act",
		FilingDeadline: "At customs clearance before release",
		ETIMSRequired:  true,
		Summary:        "Import items declared on customs must be synced via OSCU /selectImportItemList and /updateImportItem.",
		Examples:       []string{"Imported laptops/hardware", "Imported raw materials"},
	},
	{
		Code:           "CIT_CGT",
		Name:           "Corporate Income Tax (CIT) & Capital Gains Tax (CGT)",
		Category:       "Direct Tax",
		RateSummary:    "CIT is generally 30% for resident companies and Kenyan permanent establishments from income year 2024. The general CGT rate is 15%.",
		Threshold:      "CIT on annual taxable corporate profit; CGT on transfer of Kenyan property/shares.",
		LegalBasis:     "Income Tax Act",
		FilingDeadline: "CIT: 6 months after financial year-end; CGT: upon transfer",
		ETIMSRequired:  false,
		Summary:        "Supply the income year for corporation tax. The permanent establishment rate is 37.5% through 2023 and 30% from 2024. Repatriated income follows separate rules.",
		Examples:       []string{"Limited company annual return", "Sale of land or unlisted shares"},
	},
}

var vatScheduleCatalog = []ScheduleItem{
	// Code A: Exempt (First Schedule)
	{Name: "Unprocessed Maize, Wheat, Rice & Beans", Category: "Agriculture & Basic Food", TaxType: TaxExempt, RatePercent: "0%", InputVATRecoverable: false, LegalSchedule: "VAT Act First Schedule, Part I", ItemClassHint: "50221100", Notes: "Unprocessed staple cereals and legumes are VAT-exempt.", Keywords: []string{"maize", "corn", "beans", "rice", "wheat", "unprocessed", "grain", "cereal"}},
	{Name: "Fresh Milk, Unprocessed Meat, Fish & Eggs", Category: "Agriculture & Basic Food", TaxType: TaxExempt, RatePercent: "0%", InputVATRecoverable: false, LegalSchedule: "VAT Act First Schedule, Part I", ItemClassHint: "50131700", Notes: "Unprocessed animal produce and fresh milk are VAT-exempt.", Keywords: []string{"milk", "fresh milk", "meat", "beef", "fish", "eggs", "chicken", "vegetables", "tomatoes", "onions"}},
	{Name: "Medical, Dental, Hospital & Veterinary Services", Category: "Healthcare", TaxType: TaxExempt, RatePercent: "0%", InputVATRecoverable: false, LegalSchedule: "VAT Act First Schedule, Part II", ItemClassHint: "85101500", Notes: "Healthcare consultations, hospital care, and veterinary services are VAT-exempt.", Keywords: []string{"medical", "hospital", "clinic", "doctor", "dental", "veterinary", "consultation", "health", "healthcare", "lab", "pharmacy"}},
	{Name: "Educational & Training Services", Category: "Education", TaxType: TaxExempt, RatePercent: "0%", InputVATRecoverable: false, LegalSchedule: "VAT Act First Schedule, Part II", ItemClassHint: "86101500", Notes: "Tuition and educational services provided by registered institutions are VAT-exempt.", Keywords: []string{"education", "school", "tuition", "university", "college", "training", "course"}},
	{Name: "Core Banking & Financial Services", Category: "Financial Services", TaxType: TaxExempt, RatePercent: "0%", InputVATRecoverable: false, LegalSchedule: "VAT Act First Schedule, Part II", ItemClassHint: "84121500", Notes: "Loan interest, deposits, and core financial intermediation are exempt (note: bank/mobile fees attract Excise).", Keywords: []string{"loan", "interest", "deposit", "banking", "insurance", "premium", "reinsurance"}},
	{Name: "Public Passenger Transport", Category: "Transport", TaxType: TaxExempt, RatePercent: "0%", InputVATRecoverable: false, LegalSchedule: "VAT Act First Schedule, Part II", ItemClassHint: "78111800", Notes: "Passenger transport by road, rail, or air (excluding tour/charter) is VAT-exempt.", Keywords: []string{"bus", "matatu", "passenger", "transport", "flight", "ticket"}},
	{Name: "Residential Rent & Land", Category: "Real Estate", TaxType: TaxExempt, RatePercent: "0%", InputVATRecoverable: false, LegalSchedule: "VAT Act First Schedule, Part II", ItemClassHint: "80131500", Notes: "Supply/leasing of residential premises and land is VAT-exempt (commercial rent is 16%).", Keywords: []string{"residential rent", "apartment rent", "house rent", "land"}},

	// Code C: Zero-Rated (Second Schedule)
	{Name: "Exported Goods (Coffee, Tea, Flowers, Manufactured Goods)", Category: "Exports", TaxType: TaxZeroRated, RatePercent: "0%", InputVATRecoverable: true, LegalSchedule: "VAT Act Second Schedule, Part A", ItemClassHint: "50201700", Notes: "Direct exports of taxable goods with customs proof of export are zero-rated (0%) with full input VAT claim.", Keywords: []string{"export", "exported", "coffee", "tea", "flowers", "horticulture", "overseas"}},
	{Name: "Exported Taxable Services", Category: "Exports", TaxType: TaxZeroRated, RatePercent: "0%", InputVATRecoverable: true, LegalSchedule: "VAT Act Second Schedule, Part A", ItemClassHint: "81111500", Notes: "Services used/consumed outside Kenya qualify as zero-rated exports.", Keywords: []string{"exported service", "export service", "offshore", "foreign client", "international consulting"}},
	{Name: "International Freight & Transport", Category: "Exports & Logistics", TaxType: TaxZeroRated, RatePercent: "0%", InputVATRecoverable: true, LegalSchedule: "VAT Act Second Schedule, Part A", ItemClassHint: "78101800", Notes: "International air/sea/road freight outside Kenya is zero-rated.", Keywords: []string{"international freight", "shipping", "air cargo", "sea freight"}},
	{Name: "Supplies to EPZ / SEZ / Diplomats", Category: "Privileged Supplies", TaxType: TaxZeroRated, RatePercent: "0%", InputVATRecoverable: true, LegalSchedule: "VAT Act Second Schedule, Part B", ItemClassHint: "43230000", Notes: "Supplies to Export Processing Zones, Special Economic Zones, and diplomats with KRA exemption certificates.", Keywords: []string{"epz", "sez", "diplomat", "embassy", "ngo exemption", "privileged"}},
	{Name: "Specified Pharmaceutical & Agricultural Inputs", Category: "Zero-Rated Inputs", TaxType: TaxZeroRated, RatePercent: "0%", InputVATRecoverable: true, LegalSchedule: "VAT Act Second Schedule", ItemClassHint: "51101500", Notes: "Designated raw inputs for local pharmaceutical manufacturing and specified agricultural inputs.", Keywords: []string{"pharmaceutical raw", "medicine input", "fertilizer", "pest control"}},

	// Code B: Standard 16%
	{Name: "Software, SaaS, CPaaS & Cloud Subscriptions", Category: "Technology & Digital", TaxType: TaxStandard, RatePercent: "16%", InputVATRecoverable: true, LegalSchedule: "VAT Act Section 5(2)(b)", ItemClassHint: "43231500", Notes: "Software licenses, CPaaS, cloud hosting, and digital services supplied in Kenya attract 16% VAT.", Keywords: []string{"software", "saas", "cpaas", "zoho", "cloud", "subscription", "license", "api", "hosting", "app"}},
	{Name: "Professional, Consulting, Legal & Accounting Services", Category: "Professional Services", TaxType: TaxStandard, RatePercent: "16%", InputVATRecoverable: true, LegalSchedule: "VAT Act Section 5(2)(b)", ItemClassHint: "80101500", ExtraLevies: []string{"Withholding Tax (5% resident / 20% non-resident)"}, Notes: "Standard 16% VAT; B2B payers also deduct 5% WHT (resident) or 20% WHT (non-resident).", Keywords: []string{"consulting", "legal", "lawyer", "accounting", "audit", "advisory", "professional", "management"}},
	{Name: "Hotel Accommodation, Restaurants & Catering", Category: "Hospitality", TaxType: TaxStandard, RatePercent: "16%", InputVATRecoverable: true, LegalSchedule: "VAT Act Section 5(2)(b) + Tourism Act", ItemClassHint: "90111500", ExtraLevies: []string{"2% Catering & Tourism Development Levy (CTDL)"}, Notes: "Hospitality services attract 16% VAT plus 2% Tourism Levy on the net base.", Keywords: []string{"hotel", "restaurant", "catering", "lodge", "accommodation", "dining", "meal", "conference"}},
	{Name: "Telecoms, Airtime & Mobile Money Fees", Category: "Telecommunications", TaxType: TaxStandard, RatePercent: "16%", InputVATRecoverable: true, LegalSchedule: "VAT Act + Excise Duty Act", ItemClassHint: "83111600", ExtraLevies: []string{"15% Excise Duty"}, Notes: "Airtime, data, and mobile money transfer fees attract 15% Excise Duty plus 16% VAT on (base + excise).", Keywords: []string{"telecom", "airtime", "data", "mobile money", "mpesa fee", "sms"}},
	{Name: "Petroleum & Fuel (Petrol, Diesel, Kerosene)", Category: "Energy & Fuel", TaxType: TaxStandard, RatePercent: "16%", InputVATRecoverable: true, LegalSchedule: "Finance Act 2023 (harmonized from 8% to 16%)", ItemClassHint: "15101500", Notes: "Finance Act 2023 moved petroleum products from 8% to standard 16% VAT.", Keywords: []string{"petrol", "diesel", "fuel", "kerosene", "gasoline", "lubricant"}},
	{Name: "General Retail, Electronics, Hardware & Commercial Rent", Category: "General Goods & Property", TaxType: TaxStandard, RatePercent: "16%", InputVATRecoverable: true, LegalSchedule: "VAT Act Section 5(2)(b)", ItemClassHint: "43211500", Notes: "Electronics, furniture, hardware, processed foods, and commercial office rent attract 16% VAT.", Keywords: []string{"electronics", "laptop", "phone", "hardware", "furniture", "commercial rent", "office", "retail", "merchandise", "goods"}},

	// Code D: Non-VAT
	{Name: "Non-VAT Registered SME (< KES 5M Turnover) / Salaries / Statutory Fines", Category: "Out of VAT Scope", TaxType: TaxNonVAT, RatePercent: "0%", InputVATRecoverable: false, LegalSchedule: "VAT Act (Out of Scope)", ItemClassHint: "80111600", Notes: "Transactions outside VAT scope (non-VAT-registered SMEs, salaries, statutory fines, pure disbursements).", Keywords: []string{"salary", "wages", "fine", "penalty", "disbursement", "non-vat", "non vat", "unregistered"}},

	// Code E: Reduced 8%
	{Name: "Historical 8% VAT Rate", Category: "Historical rate", TaxType: TaxReduced, RatePercent: "8%", InputVATRecoverable: true, LegalSchedule: "Former petroleum VAT rate under the VAT Act", ItemClassHint: "15100000", Notes: "The 8% petroleum VAT rate was deleted from 1 July 2023.", Keywords: []string{"8%", "reduced rate"}},
}

// AllTaxGuides returns all documented Kenyan statutory tax heads.
func AllTaxGuides() []TaxGuideEntry {
	out := slices.Clone(taxGuides)
	for i := range out {
		out[i].Examples = slices.Clone(out[i].Examples)
	}
	return out
}

// taxGuideAliases maps separator-insensitive keys (names people actually type)
// to guide codes.
var taxGuideAliases = map[string]string{
	"vat": "VAT", "valueaddedtax": "VAT", "valueadded": "VAT",
	"wht": "WHT", "withholdingtax": "WHT", "withholding": "WHT", "incometaxwithholding": "WHT",
	"whvat": "WHVAT", "withholdingvat": "WHVAT",
	"tot": "TOT", "turnovertax": "TOT", "turnover": "TOT",
	"paye": "PAYE", "payasyouearn": "PAYE", "payroll": "PAYE", "employmenttax": "PAYE",
	"excise": "EXCISE", "exciseduty": "EXCISE",
	"tourism": "TOURISM", "ctdl": "TOURISM", "tourismlevy": "TOURISM", "cateringlevy": "TOURISM",
	"sept": "SEPT", "significanteconomicpresencetax": "SEPT", "dst": "SEPT", "digitalservicetax": "SEPT",
	"mri": "MRI", "rentalincome": "MRI", "monthlyrentalincome": "MRI", "rentaltax": "MRI",
	"import": "IMPORT", "imports": "IMPORT", "customs": "IMPORT", "importduty": "IMPORT", "customsduty": "IMPORT",
	"citcgt": "CIT_CGT", "cit": "CIT_CGT", "cgt": "CIT_CGT", "corporatetax": "CIT_CGT",
	"capitalgainstax": "CIT_CGT", "corporationtax": "CIT_CGT",
}

// GetTaxGuide returns the guide entry for a given tax head code (e.g. "VAT", "WHT", "PAYE", "TOT").
// Names and misspellings are resolved too: "withholding tax", "payee" (for PAYE),
// and "customs" all find their entry; unknown codes suggest the closest match.
func GetTaxGuide(code string) (*TaxGuideEntry, error) {
	key := fuzzy.Key(code)
	target := strings.ToUpper(strings.TrimSpace(code))
	if alias, ok := taxGuideAliases[key]; ok {
		target = alias
	}
	for _, g := range taxGuides {
		if g.Code == target {
			g.Examples = slices.Clone(g.Examples)
			return &g, nil
		}
	}
	if best, _, ok := fuzzy.Closest(code, []string{"VAT", "WHT", "WHVAT", "TOT", "PAYE", "EXCISE", "TOURISM", "SEPT", "MRI", "IMPORT", "CIT_CGT"}, 1); ok {
		for _, g := range taxGuides {
			if g.Code == best {
				g.Examples = slices.Clone(g.Examples)
				return &g, nil
			}
		}
	}
	return nil, fmt.Errorf("unknown Kenyan tax guide code %q (available: VAT, WHT, WHVAT, TOT, PAYE, EXCISE, TOURISM, SEPT, MRI, IMPORT, CIT_CGT)%s",
		code, fuzzy.DidYouMean(code, []string{"VAT", "WHT", "WHVAT", "TOT", "PAYE", "EXCISE", "TOURISM", "SEPT", "MRI", "IMPORT", "CIT_CGT"}))
}

// SearchTaxGuide searches Kenyan tax guides by keyword.
func SearchTaxGuide(query string) []TaxGuideEntry {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return AllTaxGuides()
	}
	var out []TaxGuideEntry
	for _, g := range taxGuides {
		hay := strings.ToLower(g.Code + " " + g.Name + " " + g.Category + " " + g.Summary + " " + strings.Join(g.Examples, " "))
		if strings.Contains(hay, q) {
			g.Examples = slices.Clone(g.Examples)
			out = append(out, g)
		}
	}
	return out
}

// VATScheduleItems returns curated Kenyan supplies for a specific TaxType (or all if empty).
// Aliases such as "standard" or "b" resolve like NormalizeTaxType.
func VATScheduleItems(taxType TaxType) []ScheduleItem {
	if taxType != "" {
		if norm, err := NormalizeTaxType(string(taxType)); err == nil {
			taxType = norm
		}
	}
	var out []ScheduleItem
	for _, item := range vatScheduleCatalog {
		if taxType == "" || item.TaxType == taxType {
			item.ExtraLevies = slices.Clone(item.ExtraLevies)
			item.Keywords = slices.Clone(item.Keywords)
			out = append(out, item)
		}
	}
	return out
}

// SuggestTax classifies a natural-language item or service description and returns
// ranked KRA VAT treatment suggestions, extra levies, and UNSPSC item class hints.
func SuggestTax(query string) []TaxSuggestion {
	q := strings.ToLower(strings.TrimSpace(query))
	const disclaimer = "Informational guidance based on Kenya VAT Act 2013 and Finance Acts; verify final tariff/HS/UNSPSC mapping with KRA eTIMS / tax advisor."
	if q == "" {
		return []TaxSuggestion{{
			Query:               query,
			TaxType:             TaxStandard,
			TaxLabel:            "General Rate (B) - 16",
			RatePercent:         "16%",
			InputVATRecoverable: true,
			LegalSchedule:       "VAT Act Section 5(2)(b)",
			Explanation:         "No item description provided; standard rate in Kenya is 16% (Code B).",
			Confidence:          "low",
			Disclaimer:          disclaimer,
		}}
	}

	type scored struct {
		item  ScheduleItem
		score int
	}
	tokens := strings.Fields(strings.NewReplacer(",", " ", ".", " ", "-", " ", "/", " ").Replace(q))
	var matches []scored
	for _, item := range vatScheduleCatalog {
		score := 0
		nameLower := strings.ToLower(item.Name)
		if strings.Contains(nameLower, q) {
			score += 10
		}
		for _, kw := range item.Keywords {
			if strings.Contains(q, kw) {
				score += 6 + len(strings.Fields(kw))
			}
		}
		for _, tok := range tokens {
			if len(tok) < 2 {
				continue
			}
			for _, kw := range item.Keywords {
				if kw == tok {
					score += 4
				} else if strings.Contains(kw, tok) {
					score += 2
				} else if len(tok) >= 4 && !strings.Contains(kw, " ") &&
					fuzzy.Levenshtein(tok, kw) <= 1 {
					// One-edit misspellings of keywords ("softwere",
					// "restarant", "hotle") still classify.
					score += 2
				}
			}
			if strings.Contains(nameLower, tok) {
				score += 2
			}
		}
		if score > 0 {
			matches = append(matches, scored{item: item, score: score})
		}
	}

	sort.Slice(matches, func(i, j int) bool {
		if matches[i].score != matches[j].score {
			return matches[i].score > matches[j].score
		}
		return matches[i].item.Name < matches[j].item.Name
	})

	if len(matches) == 0 {
		return []TaxSuggestion{{
			Query:               query,
			TaxType:             TaxStandard,
			TaxLabel:            taxTypeCatalog[TaxStandard].SummaryLabel,
			RatePercent:         "16%",
			InputVATRecoverable: true,
			LegalSchedule:       "VAT Act 2013, Section 5(2)(b) (Default Standard Rate)",
			Explanation:         "No specific First Schedule (Exempt) or Second Schedule (Zero-Rated) match found; general goods and services default to 16% VAT (Code B).",
			Confidence:          "default",
			Disclaimer:          disclaimer,
		}}
	}

	limit := len(matches)
	if limit > 3 {
		limit = 3
	}
	out := make([]TaxSuggestion, 0, limit)
	for i := 0; i < limit; i++ {
		m := matches[i]
		info := taxTypeCatalog[m.item.TaxType]
		conf := "medium"
		if m.score >= 8 {
			conf = "high"
		}
		out = append(out, TaxSuggestion{
			Query:               query,
			TaxType:             m.item.TaxType,
			TaxLabel:            info.SummaryLabel,
			RatePercent:         m.item.RatePercent,
			InputVATRecoverable: m.item.InputVATRecoverable,
			LegalSchedule:       m.item.LegalSchedule,
			ItemClassHint:       m.item.ItemClassHint,
			ExtraLevies:         slices.Clone(m.item.ExtraLevies),
			Explanation:         m.item.Notes,
			Confidence:          conf,
			Disclaimer:          disclaimer,
		})
	}
	return out
}
