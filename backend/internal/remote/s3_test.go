// SPDX-License-Identifier: AGPL-3.0-only

package remote

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/johannesboyne/gofakes3"
	"github.com/johannesboyne/gofakes3/backend/s3mem"
)

// The real AWS SDK talking HTTP to an in-memory S3 server: signing, multipart and listing are exercised for real.
func newFakeS3(t *testing.T) Config {
	t.Helper()
	be := s3mem.New()
	if err := be.CreateBucket("dumps"); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(gofakes3.New(be).Server())
	t.Cleanup(srv.Close)
	return Config{Kind: KindS3, Endpoint: srv.URL, Bucket: "dumps", AccessKey: "AK", SecretKey: "SK", PathStyle: true, Prefix: "findiff"}
}

func TestS3Store(t *testing.T) {
	ctx := context.Background()
	cfg := newFakeS3(t)
	s, _, err := Open(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := Probe(ctx, s); err != nil {
		t.Fatalf("probe: %v", err)
	}
	// larger than one 16 MiB part: forces a multipart upload
	big := strings.Repeat("0123456789abcdef", 2<<20) // 32 MiB
	if err := s.Put(ctx, "erp/erp-1.fdump", strings.NewReader(big), -1); err != nil {
		t.Fatalf("put: %v", err)
	}
	if err := s.Put(ctx, "erp/erp-2.fdump", strings.NewReader("small"), 5); err != nil {
		t.Fatal(err)
	}
	objs, err := s.List(ctx, "erp/")
	if err != nil || len(objs) != 2 {
		t.Fatalf("list: %v %+v", err, objs)
	}
	for _, o := range objs {
		if o.Key == "erp/erp-1.fdump" && o.Size != int64(len(big)) {
			t.Fatalf("size %d", o.Size)
		}
		if !strings.HasPrefix(o.Key, "erp/") {
			t.Fatalf("key %q still carries the prefix", o.Key)
		}
	}
	if err := s.Delete(ctx, "erp/erp-1.fdump"); err != nil {
		t.Fatal(err)
	}
	if objs, _ = s.List(ctx, "erp/"); len(objs) != 1 {
		t.Fatalf("after delete: %+v", objs)
	}
}

func TestS3WrongBucketIsExplained(t *testing.T) {
	cfg := newFakeS3(t)
	cfg.Bucket = "nope"
	s, _, _ := Open(context.Background(), cfg)
	err := Probe(context.Background(), s)
	if err == nil || !strings.Contains(err.Error(), "bucket does not exist") {
		t.Fatalf("got %v", err)
	}
}
