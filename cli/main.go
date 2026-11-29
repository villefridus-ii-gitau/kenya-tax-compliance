// Command kenya-tax-compliance provides a CLI for Kenyan tax calculation,
// supply classification, KRA tax guide lookup, eTIMS invoice/receipt generation,
// live verification, and running the HTTP/Studio UI server.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"

	ktc "github.com/kenya-tax-compliance/kenya-tax-compliance"
	"github.com/kenya-tax-compliance/kenya-tax-compliance/api"
	"github.com/kenya-tax-compliance/kenya-tax-compliance/money"
	"github.com/kenya-tax-compliance/kenya-tax-compliance/routes"
	_ "github.com/kenya-tax-compliance/kenya-tax-compliance/store/sql/drivers"
	"github.com/kenya-tax-compliance/kenya-tax-compliance/taxhub"
	"github.com/kenya-tax-compliance/kenya-tax-compliance/verify"
)

func main() {
	if len(os.Args) < 2 {
		printUsage()
		os.Exit(2)
	}
	sub := os.Args[1]
	args := os.Args[2:]
	var err error
	switch sub {
	case "calc":
		err = runCalc(args)
	case "suggest":
		err = runSuggest(args)
	case "guide":
		err = runGuide(args)
	case "invoice":
		err = runInvoice(args)
	case "verify":
		err = runVerify(args)
	case "serve":
		err = runServe(args)
	case "routes":
		err = runRoutes(args)
	case "-h", "--help", "help":
		printUsage()
		return
	default:
		err = fmt.Errorf("unknown subcommand %q", sub)
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}
}

func printUsage() {
	fmt.Println(`kenya-tax-compliance — KRA eTIMS OSCU v2.0 & Kenyan Tax CLI

Usage:
  kenya-tax-compliance calc     --price 522 --tax B [--inclusive] [--qty 1]
  kenya-tax-compliance suggest  "<item or service description>"
  kenya-tax-compliance guide    [VAT|WHT|WHVAT|TOT|PAYE|EXCISE|TOURISM|SEPT|MRI|IMPORT|CIT_CGT]
  kenya-tax-compliance invoice  --price 522 --tax B [--inclusive] [--desc "..."] [--format thermal80|pdf|html|json] [--out file]
  kenya-tax-compliance verify   [--db-dialect sqlite] [--db-dsn ./tax.db] [--tenant demo]
  kenya-tax-compliance serve    [--addr 127.0.0.1:8094] [--auth-token secret] [--db-dialect sqlite] [--db-dsn ./tax.db]
  kenya-tax-compliance routes   [--category oscu]`)
}

func runCalc(args []string) error {
	fs := flag.NewFlagSet("calc", flag.ContinueOnError)
	price := fs.Float64("price", 0, "unit price in KES")
	taxCode := fs.String("tax", "B", "KRA tax type (A=Exempt, B=16%, C=Zero-Rated, D=Non-VAT, E=8%)")
	inclusive := fs.Bool("inclusive", false, "price includes VAT")
	qty := fs.Int64("qty", 1, "quantity")
	if err := fs.Parse(args); err != nil {
		return err
	}
	tt, err := ktc.NormalizeTaxType(*taxCode)
	if err != nil {
		return err
	}
	mode := ktc.PriceExclusive
	if *inclusive {
		mode = ktc.PriceInclusive
	}
	res, err := ktc.CalculatePrice(ktc.PriceInput{
		MajorPrice: *price,
		Quantity:   *qty,
		TaxType:    tt,
		PriceMode:  mode,
	})
	if err != nil {
		return err
	}
	fmt.Printf("Tax Type: %s (%s) | Mode: %s\n", res.TaxType, res.TaxRatePercent, res.PriceMode)
	fmt.Printf("Taxable:  %s\n", ktc.Format(res.TaxableCents, "KES"))
	fmt.Printf("VAT/Tax:  %s\n", ktc.Format(res.TaxCents, "KES"))
	fmt.Printf("Total:    %s\n", ktc.Format(res.TotalCents, "KES"))
	return nil
}

func runSuggest(args []string) error {
	q := strings.Join(args, " ")
	sugs := ktc.SuggestTax(q)
	for i, s := range sugs {
		fmt.Printf("%d. [%s - %s] %s\n   Input VAT Claimable: %v | Legal: %s\n   %s\n",
			i+1, s.TaxType, s.RatePercent, s.TaxLabel, s.InputVATRecoverable, s.LegalSchedule, s.Explanation)
		if len(s.ExtraLevies) > 0 {
			fmt.Printf("   Extra Levies: %s\n", strings.Join(s.ExtraLevies, ", "))
		}
	}
	return nil
}

func runGuide(args []string) error {
	if len(args) > 0 && strings.TrimSpace(args[0]) != "" {
		g, err := ktc.GetTaxGuide(args[0])
		if err != nil {
			return err
		}
		b, _ := json.MarshalIndent(g, "", "  ")
		fmt.Println(string(b))
		return nil
	}
	for _, g := range ktc.AllTaxGuides() {
		fmt.Printf("%-8s %-45s %s\n", g.Code, g.Name, g.RateSummary)
	}
	return nil
}

func runInvoice(args []string) error {
	fs := flag.NewFlagSet("invoice", flag.ContinueOnError)
	price := fs.Float64("price", 522.00, "unit price in KES")
	taxCode := fs.String("tax", "B", "KRA tax code A-E")
	inclusive := fs.Bool("inclusive", true, "price includes VAT")
	qty := fs.Int64("qty", 1, "quantity")
	desc := fs.String("desc", "Service : Zoho CPaaS", "line description")
	buyer := fs.String("buyer", "Test", "buyer name")
	format := fs.String("format", "thermal80", "output format: thermal80, thermal58, pdf, html, json")
	outPath := fs.String("out", "", "optional file path to write output")
	if err := fs.Parse(args); err != nil {
		return err
	}
	tt, err := ktc.NormalizeTaxType(*taxCode)
	if err != nil {
		return err
	}
	mode := ktc.PriceExclusive
	if *inclusive {
		mode = ktc.PriceInclusive
	}
	client, err := ktc.NewMemoryClient()
	if err != nil {
		return err
	}
	defer client.Close()

	ctx := context.Background()
	res, err := client.QuickInvoice(ctx, ktc.QuickInvoiceRequest{
		ItemCode:    "3570100F",
		Description: *desc,
		PriceCents:  money.FromMajor(*price),
		Quantity:    *qty,
		TaxType:     tt,
		PriceMode:   mode,
		Paid:        true,
		BuyerName:   *buyer,
	})
	if err != nil {
		return err
	}
	data, _, err := client.RenderReceipt(ctx, "", res.Document.ID, *format)
	if err != nil {
		return err
	}
	if *outPath != "" {
		if err := os.WriteFile(*outPath, data, 0644); err != nil {
			return err
		}
		fmt.Printf("Wrote %s (%d bytes)\n", *outPath, len(data))
		return nil
	}
	fmt.Println(string(data))
	return nil
}

func runVerify(args []string) error {
	fs := flag.NewFlagSet("verify", flag.ContinueOnError)
	dialect := fs.String("db-dialect", "", "SQL dialect (sqlite, postgres, mysql)")
	dsn := fs.String("db-dsn", "", "SQL DSN")
	tenant := fs.String("tenant", "verify-kra", "tenant ID")
	if err := fs.Parse(args); err != nil {
		return err
	}
	ctx := context.Background()
	hub, err := taxhub.New(ctx, taxhub.Config{
		Dialect:     ktc.Dialect(*dialect),
		DSN:         *dsn,
		AutoMigrate: *dsn != "",
		Environment: ktc.EnvLocal,
	})
	if err != nil {
		return err
	}
	defer hub.Close()

	rep := verify.NewRunner(verify.Options{Hub: hub, TenantID: *tenant}).Run(ctx)
	fmt.Print(rep.FormatText())
	if !rep.Passed {
		return fmt.Errorf("%d verification check(s) failed", rep.FailedCnt)
	}
	return nil
}

func runServe(args []string) error {
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	addr := fs.String("addr", "127.0.0.1:8094", "listen address")
	authToken := fs.String("auth-token", "", "Bearer auth token for mutations")
	dialect := fs.String("db-dialect", "", "SQL dialect (sqlite, postgres, mysql)")
	dsn := fs.String("db-dsn", "", "SQL DSN")
	if err := fs.Parse(args); err != nil {
		return err
	}
	ctx := context.Background()
	hub, err := taxhub.New(ctx, taxhub.Config{
		Dialect:                       ktc.Dialect(*dialect),
		DSN:                           *dsn,
		AutoMigrate:                   *dsn != "",
		Environment:                   ktc.EnvLocal,
		APIAuthToken:                  *authToken,
		AllowUnauthenticatedMutations: *authToken == "",
	})
	if err != nil {
		return err
	}
	defer hub.Close()

	srv := api.NewServerWithOptions(hub, api.ServerOptions{
		VerifyFunc: func(vctx context.Context) (any, error) {
			return verify.NewRunner(verify.Options{Hub: hub}).Run(vctx), nil
		},
	})
	httpSrv := &http.Server{
		Addr:              *addr,
		Handler:           srv,
		ReadHeaderTimeout: 10 * time.Second,
	}
	fmt.Printf("Kenya Tax Compliance Studio listening on http://%s/ui/\n", *addr)
	return httpSrv.ListenAndServe()
}

func runRoutes(args []string) error {
	fs := flag.NewFlagSet("routes", flag.ContinueOnError)
	cat := fs.String("category", "", "filter by category")
	if err := fs.Parse(args); err != nil {
		return err
	}
	list, err := routes.ResolveCategory(*cat)
	if err != nil {
		return err
	}
	for _, r := range list {
		fmt.Printf("%-8s %-34s %s\n", r.Method, r.Path, r.Description)
	}
	return nil
}
