# Kenyan Tax Guide

This guide describes the library's presets and the differences identified in official sources reviewed on 29 November 2026. Choose tax treatment based on the supply, taxpayer, and transaction date. `SuggestTax` uses keyword matches against a curated list of examples.

## VAT

| Library code | Treatment | Calculation rate |
| --- | --- | --- |
| A | Exempt under the First Schedule | 0% |
| B | General rate for taxable supplies | 16% |
| C | Zero-rated under the Second Schedule | 0% |
| D | Outside the VAT scope | 0% |
| E | Historical petroleum rate | 8% |

KRA publishes 16% general and 0% zero-rated VAT. Keep the 8% preset for historical calculations before 1 July 2023. Input VAT deductibility depends on the supply and the statutory requirements. The current schedules and the Finance Act 2026 govern classification. [KRA VAT guidance](https://www.kra.go.ke/individual/filing-paying/types-of-taxes/value-added-tax) · [KRA Finance Act 2026 summary](https://www.kra.go.ke/finance-act-2026-what-it-means-for-you)

## Statutory estimates

| Calculation | Library scope |
| --- | --- |
| WHT, withholding VAT, turnover tax, and monthly rental income | Category and rate presets. Apply taxpayer eligibility, thresholds, or treaty rules in the host application. |
| Tourism levy and SEPT | The bundled tourism calculation uses a 2% levy. The SEPT preset applies 30% to deemed profits of 10% of turnover. Confirm the scope of each charge. |
| Imports | Supply the applicable tariff and excise rates. The helper uses general IDF and RDL assumptions, with product-specific exemptions and special rules handled by the host. |
| PAYE | Illustrative monthly payroll with NSSF, SHIF, and housing levy. The bundled NSSF cap uses KES 72,000. NSSF Year 4 increased the cap to KES 108,000 from February 2026 for affected payrolls. |
| Excise | Supply the effective rate or specific duty explicitly. The old betting and gaming presets use 20%. KRA's 2026 guidance specifies 5% of betting or gaming deposits. |
| CIT and CGT | The corporate helper retains a 37.5% non-resident branch preset. The Income Tax Act provides 30% for a Kenyan permanent establishment from income year 2024 and treats repatriated income separately. The capital gains helper uses the general 15% rate. |

Use the application's verified rates for affected periods before relying on the payroll, betting or gaming, or non-resident branch presets. [NSSF Year 4 notice](https://www.mygov.go.ke/sites/default/files/2026-02/Notice%20To%20Employers%20%E2%80%94%20Year%204%20%282026%29%20NSSF%20Contribution%20Rates%20.pdf) · [KRA Finance Act 2026 summary](https://www.kra.go.ke/finance-act-2026-what-it-means-for-you) · [Income Tax Act](https://www.zd.kra.go.ke/images/publications/Income-Tax-Act-2026.pdf)

`tax.Policy` can override VAT, turnover tax, and withholding income tax rates. Supply explicit rates to the excise and customs helpers when applicable.
