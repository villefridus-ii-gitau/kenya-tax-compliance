# Kenyan Tax Guide

This guide describes the library's presets and dated calculations reviewed against official sources on 30 November 2026. Choose tax treatment based on the supply, taxpayer, and transaction date. `SuggestTax` uses keyword matches against a curated list of examples.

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
| PAYE | Use `CalculatePAYEForMonth` for a resident employee's cash-salary estimate with the NSSF cap for that payroll month. |
| Excise | Use `CalculateBettingGamingExcise` for duty on deposits. Supply the applicable rate or specific duty for other excisable goods or services. |
| CIT and CGT | Use `CalculateCITForYear` for general corporation tax on taxable profit. The CGT helper uses the general 15% rate. |

## Dated statutory calculations

- **PAYE** for `2025-02` through `2026-01` uses the KES 72,000 upper earnings limit. For `2026-02` through `2027-01`, it uses KES 108,000. The employee and employer each contribute 6% up to the applicable limit. Pass regular cash allowances in gross salary and supply the eligible mortgage and insurance amounts for the month. The estimate covers resident cash-salary payroll. [Year 3 contribution guidance](https://www.mygov.go.ke/sites/default/files/2025-01/MyGov%20January%2028%2C%202025.pdf) · [NSSF Year 4 notice](https://www.mygov.go.ke/sites/default/files/2026-02/Notice%20To%20Employers%20%E2%80%94%20Year%204%20%282026%29%20NSSF%20Contribution%20Rates%20.pdf)
- **Corporation tax** covers income years from 2021 at the general rate. A Kenyan permanent establishment uses 37.5% through 2023 and 30% from 2024. Resident companies use 30% throughout the supported period. Apply repatriated income rules and special regimes separately. [Income Tax Act, Third Schedule](https://www.zd.kra.go.ke/images/publications/Income-Tax-Act-2026.pdf)
- **Betting and gaming deposits** use 5% from 1 July 2025. The horse-racing exemption runs through 30 June 2026. From 1 July 2026, the 5% rate also applies to horse-racing deposits. Use the qualifying deposit amount as the tax base. [KRA Finance Act 2025 excise notice](https://www.kra.go.ke/news-center/public-notices/2237-adjustment-of-excise-duty-rates-for-excisable-goods-and-services-by-the-finance-act%2C-2025) · [KRA Finance Act 2026 summary](https://www.kra.go.ke/finance-act-2026-what-it-means-for-you)

The undated `CalculatePAYE` and `tax.CalculateCIT` functions expose compatibility rates. The older `betting` and `gaming` presets in `CalculateExciseDuty` also retain their compatibility rate. Use the dated calculators when an application needs the rules for a specific record. [HTTP request examples](api-and-cli.md#dated-statutory-calculations)

`tax.Policy` can override VAT, turnover tax, and withholding income tax rates. Supply explicit rates to the excise and customs helpers when applicable.
