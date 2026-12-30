// Package s3 implements a storage.Backend for S3 and S3-compatible object stores.
package s3

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
	"github.com/aws/smithy-go"

	"github.com/HinaChono/GitOL/internal/core/storage"
)

const multipartThreshold = 16 * 1024 * 1024 // 16 MiB
const multipartPartSize = 16 * 1024 * 1024

type Config struct {
	Endpoint     string
	Region       string
	Bucket       string
	Prefix       string
	AccessKey    string
	SecretKey    string
	SessionToken string
	PathStyle    bool
}

type Backend struct {
	client     *s3.Client
	bucket     string
	rootPrefix string // "" or "prefix/"
}

// New creates an S3 backend. No network calls are made during construction.
func New(ctx context.Context, cfg Config) (*Backend, error) {
	if cfg.Bucket == "" {
		return nil, errors.New("s3: bucket is required")
	}
	if cfg.Region == "" {
		return nil, errors.New("s3: region is required")
	}
	opts := []func(*awsconfig.LoadOptions) error{
		awsconfig.WithRegion(cfg.Region),
		awsconfig.WithCredentialsProvider(credentials.NewStaticCredentialsProvider(cfg.AccessKey, cfg.SecretKey, cfg.SessionToken)),
		awsconfig.WithRequestChecksumCalculation(aws.RequestChecksumCalculationWhenRequired),
		awsconfig.WithResponseChecksumValidation(aws.ResponseChecksumValidationWhenRequired),
	}
	if cfg.Endpoint != "" {
		opts = append(opts, awsconfig.WithBaseEndpoint(cfg.Endpoint))
	}
	awsCfg, err := awsconfig.LoadDefaultConfig(ctx, opts...)
	if err != nil {
		return nil, fmt.Errorf("s3: load aws config: %w", err)
	}
	client := s3.NewFromConfig(awsCfg, func(o *s3.Options) {
		o.UsePathStyle = cfg.PathStyle
		o.RequestChecksumCalculation = aws.RequestChecksumCalculationWhenRequired
		o.ResponseChecksumValidation = aws.ResponseChecksumValidationWhenRequired
	})
	prefix := strings.Trim(cfg.Prefix, "/")
	root := ""
	if prefix != "" {
		root = prefix + "/"
	}
	return &Backend{client: client, bucket: cfg.Bucket, rootPrefix: root}, nil
}

func (b *Backend) Kind() string { return "s3" }

func (b *Backend) fullKey(key string) string {
	key = strings.TrimPrefix(key, "/")
	return b.rootPrefix + key
}

func (b *Backend) relKey(full string) string {
	return strings.TrimPrefix(full, b.rootPrefix)
}

func mapError(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	var apiErr smithy.APIError
	if errors.As(err, &apiErr) {
		switch apiErr.ErrorCode() {
		case "NoSuchKey", "NotFound", "NoSuchBucket":
			return fmt.Errorf("%w: %s", storage.ErrNotFound, apiErr.ErrorMessage())
		case "PreconditionFailed", "ConditionalRequestConflict":
			return fmt.Errorf("%w: %s", storage.ErrPreconditionFailed, apiErr.ErrorMessage())
		case "AccessDenied", "InvalidAccessKeyId", "SignatureDoesNotMatch", "InvalidToken", "ExpiredToken":
			return fmt.Errorf("%w: %s", storage.ErrUnauthorized, apiErr.ErrorCode())
		case "SlowDown", "Throttling", "ThrottlingException", "RequestTimeout", "InternalError", "ServiceUnavailable", "RequestTimeTooSkewed":
			return fmt.Errorf("%w: %s", storage.ErrTransient, apiErr.ErrorCode())
		}
	}
	var httpErr interface{ HTTPStatusCode() int }
	if errors.As(err, &httpErr) {
		code := httpErr.HTTPStatusCode()
		switch {
		case code == 404:
			return fmt.Errorf("%w: %v", storage.ErrNotFound, err)
		case code == 412:
			return fmt.Errorf("%w: %v", storage.ErrPreconditionFailed, err)
		case code == 401 || code == 403:
			return fmt.Errorf("%w: %v", storage.ErrUnauthorized, err)
		case code == 409:
			return fmt.Errorf("%w: %v", storage.ErrPermanent, err)
		case code == 429 || code >= 500:
			return fmt.Errorf("%w: %v", storage.ErrTransient, err)
		default:
			return fmt.Errorf("%w: %v", storage.ErrPermanent, err)
		}
	}
	// Network errors are treated as transient; SDK already retries.
	return fmt.Errorf("%w: %v", storage.ErrTransient, err)
}

func objectInfoFromHead(key string, out *s3.HeadObjectOutput) storage.ObjectInfo {
	info := storage.ObjectInfo{Key: key, ETag: storage.NormalizeETag(aws.ToString(out.ETag))}
	if out.ContentLength != nil {
		info.Size = *out.ContentLength
	}
	if out.LastModified != nil {
		info.ModTime = out.LastModified.UTC()
	}
	return info
}

func (b *Backend) Stat(ctx context.Context, key string) (storage.ObjectInfo, error) {
	out, err := b.client.HeadObject(ctx, &s3.HeadObjectInput{Bucket: aws.String(b.bucket), Key: aws.String(b.fullKey(key))})
	if err != nil {
		return storage.ObjectInfo{}, mapError(err)
	}
	return objectInfoFromHead(key, out), nil
}

func (b *Backend) Get(ctx context.Context, key string) (io.ReadCloser, storage.ObjectInfo, error) {
	out, err := b.client.GetObject(ctx, &s3.GetObjectInput{Bucket: aws.String(b.bucket), Key: aws.String(b.fullKey(key))})
	if err != nil {
		return nil, storage.ObjectInfo{}, mapError(err)
	}
	info := storage.ObjectInfo{Key: key, ETag: storage.NormalizeETag(aws.ToString(out.ETag)), Size: aws.ToInt64(out.ContentLength)}
	if out.LastModified != nil {
		info.ModTime = out.LastModified.UTC()
	}
	return out.Body, info, nil
}

func (b *Backend) Put(ctx context.Context, key string, r io.Reader, size int64, pre *storage.Precondition) (storage.ObjectInfo, error) {
	// Conditional writes are always single-part PutObject (state/manifest are tiny).
	if pre != nil || (size >= 0 && size <= multipartThreshold) || size == 0 {
		return b.putSingle(ctx, key, r, size, pre)
	}
	return b.putMultipart(ctx, key, r, size)
}

func quoteETagHeader(e string) string {
	return `"` + storage.NormalizeETag(e) + `"`
}

func (b *Backend) putSingle(ctx context.Context, key string, r io.Reader, size int64, pre *storage.Precondition) (storage.ObjectInfo, error) {
	input := &s3.PutObjectInput{Bucket: aws.String(b.bucket), Key: aws.String(b.fullKey(key)), Body: r}
	if size >= 0 {
		input.ContentLength = aws.Int64(size)
	}
	if pre != nil {
		if pre.IfMatch != "" {
			// S3 If-Match follows the HTTP entity-tag grammar: ETags must be quoted.
			input.IfMatch = aws.String(quoteETagHeader(pre.IfMatch))
		}
		if pre.IfNoneMatch != "" {
			if pre.IfNoneMatch == "*" {
				input.IfNoneMatch = aws.String("*")
			} else {
				input.IfNoneMatch = aws.String(quoteETagHeader(pre.IfNoneMatch))
			}
		}
	}
	out, err := b.client.PutObject(ctx, input)
	if err != nil {
		return storage.ObjectInfo{}, mapError(err)
	}
	info := storage.ObjectInfo{Key: key, ETag: storage.NormalizeETag(aws.ToString(out.ETag)), ModTime: time.Now().UTC()}
	if size >= 0 {
		info.Size = size
	}
	return info, nil
}

func (b *Backend) putMultipart(ctx context.Context, key string, r io.Reader, size int64) (storage.ObjectInfo, error) {
	createOut, err := b.client.CreateMultipartUpload(ctx, &s3.CreateMultipartUploadInput{
		Bucket: aws.String(b.bucket), Key: aws.String(b.fullKey(key)),
	})
	if err != nil {
		return storage.ObjectInfo{}, mapError(err)
	}
	uploadID := aws.ToString(createOut.UploadId)
	abort := func() {
		_, _ = b.client.AbortMultipartUpload(context.Background(), &s3.AbortMultipartUploadInput{
			Bucket: aws.String(b.bucket), Key: aws.String(b.fullKey(key)), UploadId: aws.String(uploadID),
		})
	}
	var parts []types.CompletedPart
	var uploaded int64
	partNum := int32(1)
	buf := make([]byte, multipartPartSize)
	for {
		n, readErr := io.ReadFull(r, buf)
		if readErr != nil && !errors.Is(readErr, io.EOF) && !errors.Is(readErr, io.ErrUnexpectedEOF) {
			abort()
			return storage.ObjectInfo{}, mapError(readErr)
		}
		if n > 0 {
			chunk := buf[:n]
			partOut, perr := b.client.UploadPart(ctx, &s3.UploadPartInput{
				Bucket: aws.String(b.bucket), Key: aws.String(b.fullKey(key)), UploadId: aws.String(uploadID),
				PartNumber: aws.Int32(partNum), Body: bytes.NewReader(chunk), ContentLength: aws.Int64(int64(n)),
			})
			if perr != nil {
				abort()
				return storage.ObjectInfo{}, mapError(perr)
			}
			uploaded += int64(n)
			parts = append(parts, types.CompletedPart{ETag: partOut.ETag, PartNumber: aws.Int32(partNum)})
			partNum++
		}
		if errors.Is(readErr, io.EOF) || errors.Is(readErr, io.ErrUnexpectedEOF) {
			break
		}
	}
	if size >= 0 && uploaded != size {
		abort()
		return storage.ObjectInfo{}, fmt.Errorf("s3: multipart upload size mismatch: declared %d, read %d", size, uploaded)
	}
	if len(parts) == 0 {
		// Empty object: abort multipart and create via single Put.
		abort()
		return b.putSingle(ctx, key, bytes.NewReader(nil), 0, nil)
	}
	completeOut, err := b.client.CompleteMultipartUpload(ctx, &s3.CompleteMultipartUploadInput{
		Bucket: aws.String(b.bucket), Key: aws.String(b.fullKey(key)), UploadId: aws.String(uploadID),
		MultipartUpload: &types.CompletedMultipartUpload{Parts: parts},
	})
	if err != nil {
		abort()
		return storage.ObjectInfo{}, mapError(err)
	}
	return storage.ObjectInfo{Key: key, Size: uploaded, ETag: storage.NormalizeETag(aws.ToString(completeOut.ETag)), ModTime: time.Now().UTC()}, nil
}

func (b *Backend) Delete(ctx context.Context, key string) error {
	_, err := b.client.DeleteObject(ctx, &s3.DeleteObjectInput{Bucket: aws.String(b.bucket), Key: aws.String(b.fullKey(key))})
	if err != nil {
		if errors.Is(mapError(err), storage.ErrNotFound) {
			return nil
		}
		return mapError(err)
	}
	return nil
}

func (b *Backend) List(ctx context.Context, prefix, cursor string) (storage.ListPage, error) {
	relPrefix := strings.TrimPrefix(prefix, "/")
	fullPrefix := b.rootPrefix + relPrefix
	input := &s3.ListObjectsV2Input{Bucket: aws.String(b.bucket), Prefix: aws.String(fullPrefix), MaxKeys: aws.Int32(1000)}
	if cursor != "" {
		input.ContinuationToken = aws.String(cursor)
	}
	out, err := b.client.ListObjectsV2(ctx, input)
	if err != nil {
		return storage.ListPage{}, mapError(err)
	}
	objs := make([]storage.ObjectInfo, 0, len(out.Contents))
	for _, obj := range out.Contents {
		full := aws.ToString(obj.Key)
		if full == b.rootPrefix {
			continue
		}
		rel := b.relKey(full)
		if rel == "" {
			continue
		}
		info := storage.ObjectInfo{Key: rel, Size: aws.ToInt64(obj.Size), ETag: storage.NormalizeETag(aws.ToString(obj.ETag))}
		if obj.LastModified != nil {
			info.ModTime = obj.LastModified.UTC()
		}
		objs = append(objs, info)
	}
	next := ""
	if aws.ToBool(out.IsTruncated) {
		next = aws.ToString(out.NextContinuationToken)
	}
	return storage.ListPage{Objects: objs, NextCursor: next}, nil
}

func (b *Backend) MkdirExclusive(ctx context.Context, prefix string) error {
	return storage.ErrUnsupported
}

var _ storage.Backend = (*Backend)(nil)

// ListDir lists immediate children under prefix using a delimited S3 listing.
func (b *Backend) ListDir(ctx context.Context, prefix string) ([]storage.DirEntry, error) {
	relPrefix := strings.TrimPrefix(prefix, "/")
	if relPrefix != "" && !strings.HasSuffix(relPrefix, "/") {
		relPrefix += "/"
	}
	fullPrefix := b.rootPrefix + relPrefix
	seen := map[string]bool{}
	var out []storage.DirEntry
	cursor := ""
	for {
		input := &s3.ListObjectsV2Input{
			Bucket: aws.String(b.bucket), Prefix: aws.String(fullPrefix), Delimiter: aws.String("/"), MaxKeys: aws.Int32(1000),
		}
		if cursor != "" {
			input.ContinuationToken = aws.String(cursor)
		}
		page, err := b.client.ListObjectsV2(ctx, input)
		if err != nil {
			return nil, mapError(err)
		}
		for _, cp := range page.CommonPrefixes {
			full := aws.ToString(cp.Prefix)
			name := strings.TrimPrefix(full, fullPrefix)
			name = strings.TrimSuffix(name, "/")
			if name == "" || strings.Contains(name, "/") || seen["d:"+name] {
				continue
			}
			seen["d:"+name] = true
			out = append(out, storage.DirEntry{Name: name, IsDir: true})
		}
		for _, obj := range page.Contents {
			full := aws.ToString(obj.Key)
			if full == b.rootPrefix || full == fullPrefix {
				continue
			}
			name := strings.TrimPrefix(full, fullPrefix)
			if name == "" || strings.Contains(name, "/") || seen["f:"+name] {
				continue
			}
			seen["f:"+name] = true
			out = append(out, storage.DirEntry{Name: name, IsDir: false})
		}
		if !aws.ToBool(page.IsTruncated) {
			break
		}
		cursor = aws.ToString(page.NextContinuationToken)
		if cursor == "" {
			break
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].IsDir != out[j].IsDir {
			return out[i].IsDir
		}
		return out[i].Name < out[j].Name
	})
	return out, nil
}
