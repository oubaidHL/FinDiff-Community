// SPDX-License-Identifier: AGPL-3.0-only

package remote

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/feature/s3/manager"
	"github.com/aws/aws-sdk-go-v2/service/s3"
)

type s3Store struct {
	c      Config
	client *s3.Client
	up     *manager.Uploader
}

func openS3(ctx context.Context, c Config) (*s3Store, error) {
	region := c.Region
	if region == "" {
		region = "auto" // Cloudflare R2 and most S3-compatible servers accept any value
	}
	opts := s3.Options{
		Region:       region,
		Credentials:  credentials.NewStaticCredentialsProvider(c.AccessKey, c.SecretKey, ""),
		UsePathStyle: c.PathStyle,
		// A custom endpoint is not AWS: skip checksums some S3-compatible servers reject.
		RequestChecksumCalculation: aws.RequestChecksumCalculationWhenRequired,
		ResponseChecksumValidation: aws.ResponseChecksumValidationWhenRequired,
	}
	if c.Endpoint != "" {
		opts.BaseEndpoint = aws.String(strings.TrimRight(c.Endpoint, "/"))
	}
	cl := s3.New(opts)
	return &s3Store{c: c, client: cl, up: manager.NewUploader(cl, func(u *manager.Uploader) { u.PartSize = 16 << 20 })}, nil
}

func (s *s3Store) key(k string) (string, error) { return join(s.c.Prefix, k) }

func (s *s3Store) Put(ctx context.Context, key string, r io.Reader, _ int64) error {
	k, err := s.key(key)
	if err != nil {
		return err
	}
	_, err = s.up.Upload(ctx, &s3.PutObjectInput{Bucket: aws.String(s.c.Bucket), Key: aws.String(k), Body: r})
	return explainS3(err)
}

func (s *s3Store) List(ctx context.Context, prefix string) ([]Object, error) {
	base := strings.Trim(s.c.Prefix, "/")
	full := base
	if base != "" {
		full += "/"
	}
	full += strings.TrimPrefix(prefix, "/")
	var out []Object
	p := s3.NewListObjectsV2Paginator(s.client, &s3.ListObjectsV2Input{Bucket: aws.String(s.c.Bucket), Prefix: aws.String(full)})
	for p.HasMorePages() {
		page, err := p.NextPage(ctx)
		if err != nil {
			return nil, explainS3(err)
		}
		for _, o := range page.Contents {
			rel := strings.TrimPrefix(strings.TrimPrefix(aws.ToString(o.Key), base), "/")
			out = append(out, Object{Key: rel, Size: aws.ToInt64(o.Size), ModTime: aws.ToTime(o.LastModified)})
		}
	}
	return out, nil
}

func (s *s3Store) Delete(ctx context.Context, key string) error {
	k, err := s.key(key)
	if err != nil {
		return err
	}
	_, err = s.client.DeleteObject(ctx, &s3.DeleteObjectInput{Bucket: aws.String(s.c.Bucket), Key: aws.String(k)})
	return explainS3(err)
}

func (s *s3Store) Close() error { return nil }

// explainS3 turns the SDK's long operation errors into the one fact the person needs.
func explainS3(err error) error {
	if err == nil {
		return nil
	}
	var apiErr interface{ ErrorCode() string }
	if errors.As(err, &apiErr) {
		switch apiErr.ErrorCode() {
		case "AccessDenied", "Forbidden":
			return fmt.Errorf("access denied: the key needs permission to write, list and delete in this bucket (%w)", err)
		case "InvalidAccessKeyId", "SignatureDoesNotMatch":
			return fmt.Errorf("the access key or secret key is wrong (%w)", err)
		case "NoSuchBucket":
			return fmt.Errorf("the bucket does not exist (%w)", err)
		}
	}
	return err
}
