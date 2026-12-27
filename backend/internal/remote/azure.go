// SPDX-License-Identifier: AGPL-3.0-only

package remote

import (
	"context"
	"fmt"
	"io"
	"strings"

	"github.com/Azure/azure-sdk-for-go/sdk/storage/azblob"
	"github.com/Azure/azure-sdk-for-go/sdk/storage/azblob/blob"
	"github.com/Azure/azure-sdk-for-go/sdk/storage/azblob/container"
)

type azureStore struct {
	c      Config
	client *azblob.Client
}

func openAzure(c Config) (*azureStore, error) {
	cred, err := azblob.NewSharedKeyCredential(c.Account, c.AccountKey)
	if err != nil {
		return nil, fmt.Errorf("the account key is not valid: %w", err)
	}
	url := strings.TrimRight(c.Endpoint, "/")
	if url == "" {
		url = fmt.Sprintf("https://%s.blob.core.windows.net", c.Account)
	}
	cl, err := azblob.NewClientWithSharedKeyCredential(url, cred, nil)
	if err != nil {
		return nil, err
	}
	return &azureStore{c: c, client: cl}, nil
}

func (a *azureStore) Put(ctx context.Context, key string, r io.Reader, _ int64) error {
	k, err := join(a.c.Prefix, key)
	if err != nil {
		return err
	}
	_, err = a.client.UploadStream(ctx, a.c.Container, k, r, nil)
	return err
}

func (a *azureStore) List(ctx context.Context, prefix string) ([]Object, error) {
	base := strings.Trim(a.c.Prefix, "/")
	full := base
	if base != "" {
		full += "/"
	}
	full += strings.TrimPrefix(prefix, "/")
	var out []Object
	pager := a.client.NewListBlobsFlatPager(a.c.Container, &container.ListBlobsFlatOptions{Prefix: &full})
	for pager.More() {
		page, err := pager.NextPage(ctx)
		if err != nil {
			return nil, err
		}
		for _, b := range page.Segment.BlobItems {
			if b.Name == nil || b.Properties == nil {
				continue
			}
			o := Object{Key: strings.TrimPrefix(strings.TrimPrefix(*b.Name, base), "/")}
			if b.Properties.ContentLength != nil {
				o.Size = *b.Properties.ContentLength
			}
			if b.Properties.LastModified != nil {
				o.ModTime = *b.Properties.LastModified
			}
			out = append(out, o)
		}
	}
	return out, nil
}

func (a *azureStore) Delete(ctx context.Context, key string) error {
	k, err := join(a.c.Prefix, key)
	if err != nil {
		return err
	}
	_, err = a.client.DeleteBlob(ctx, a.c.Container, k, &blob.DeleteOptions{})
	return err
}

func (a *azureStore) Close() error { return nil }
