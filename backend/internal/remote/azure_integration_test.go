// SPDX-License-Identifier: AGPL-3.0-only

package remote

// Runs against a real Azure Blob endpoint, e.g. Azurite:
//
//	docker run -p 10000:10000 mcr.microsoft.com/azure-storage/azurite azurite-blob --blobHost 0.0.0.0
//	FINDIFF_TEST_AZURE_ENDPOINT=http://127.0.0.1:10000/devstoreaccount1 go test ./internal/remote -run Azure
//
// Uses Azurite's published development account and key.

import (
	"context"
	"os"
	"strings"
	"testing"
)

const azuriteKey = "Eby8vdM02xNOcqFlqUwJPLlmEtlCDXJ1OUzFT50uSRZ6IFsuFq2UVErCz4I6tq/K1SZFPTOtr/KBHBeksoGMGw=="

func TestAzureStore(t *testing.T) {
	ep := os.Getenv("FINDIFF_TEST_AZURE_ENDPOINT")
	if ep == "" {
		t.Skip("FINDIFF_TEST_AZURE_ENDPOINT not set")
	}
	ctx := context.Background()
	cfg := Config{Kind: KindAzure, Endpoint: ep, Account: "devstoreaccount1", AccountKey: azuriteKey, Container: "dumps", Prefix: "findiff"}
	az, err := openAzure(cfg)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = az.client.CreateContainer(ctx, cfg.Container, nil) // exists already on reruns
	if err := Probe(ctx, az); err != nil {
		t.Fatalf("probe: %v", err)
	}
	if err := az.Put(ctx, "erp/erp-1.fdump", strings.NewReader(strings.Repeat("x", 9<<20)), -1); err != nil {
		t.Fatal(err)
	}
	objs, err := az.List(ctx, "erp/")
	if err != nil || len(objs) != 1 || objs[0].Key != "erp/erp-1.fdump" || objs[0].Size != 9<<20 {
		t.Fatalf("list %v %+v", err, objs)
	}
	if err := az.Delete(ctx, "erp/erp-1.fdump"); err != nil {
		t.Fatal(err)
	}
}
