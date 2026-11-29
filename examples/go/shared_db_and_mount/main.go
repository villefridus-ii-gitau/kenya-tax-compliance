package main

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"net/http/httptest"

	ktc "github.com/kenya-tax-compliance/kenya-tax-compliance"
	_ "github.com/kenya-tax-compliance/kenya-tax-compliance/store/sql/drivers"
)

func main() {
	ctx := context.Background()
	client, err := ktc.New(ctx, ktc.Config{
		Dialect:                       ktc.DialectSQLite,
		DSN:                           ":memory:",
		AutoMigrate:                   true,
		Environment:                   ktc.EnvLocal,
		AllowUnauthenticatedMutations: true,
	})
	if err != nil {
		log.Fatal(err)
	}
	defer client.Close()

	mux := http.NewServeMux()
	if _, err := ktc.Mount(mux, client.Hub, ktc.MountOptions{Prefix: "/api/tax"}); err != nil {
		log.Fatal(err)
	}
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/tax/health", nil))
	fmt.Printf("Mounted /api/tax/health -> %d %s\n", rec.Code, rec.Body.String())
}
