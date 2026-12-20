// Package storage keeps file contents in RustFS through its S3 interface. Keys are made here, never taken from a
// client; contents stream through and are never held whole in memory; every part carries its SHA-256, which the
// store checks before it keeps the part.
package storage

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	v4 "github.com/aws/aws-sdk-go-v2/aws/signer/v4"
	awshttp "github.com/aws/aws-sdk-go-v2/aws/transport/http"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
	"github.com/aws/smithy-go"
	"github.com/google/uuid"
)

// PartSize is the size of every part of an upload but the last. S3 needs at least 5 MiB; 8 MiB keeps a lost
// connection cheap to repeat and the number of parts of a large file well under S3's 10,000.
const PartSize = 8 << 20

// MaxParts is S3's limit on the parts of one upload, which bounds a file at 80 GB with PartSize.
const MaxParts = 10000

var ErrNotFound = errors.New("storage: no such object")

type Config struct {
	Endpoint  string // http://rustfs:9000, on the private network only
	Region    string
	AccessKey string
	SecretKey string
	Bucket    string
}

type Store struct {
	s3       *s3.Client
	bucket   string
	endpoint string
}

func New(cfg Config) *Store {
	if cfg.Region == "" {
		cfg.Region = "us-east-1"
	}
	client := s3.New(s3.Options{
		Region:       cfg.Region,
		BaseEndpoint: aws.String(cfg.Endpoint),
		UsePathStyle: true,
		Credentials:  credentials.NewStaticCredentialsProvider(cfg.AccessKey, cfg.SecretKey, ""),
		// The checksum of each part is given by us; the SDK adds none of its own and asks for none back.
		RequestChecksumCalculation: aws.RequestChecksumCalculationWhenRequired,
		ResponseChecksumValidation: aws.ResponseChecksumValidationWhenRequired,
		HTTPClient:                 &http.Client{Transport: &http.Transport{MaxIdleConnsPerHost: 32, IdleConnTimeout: time.Minute}},
	})
	return &Store{s3: client, bucket: cfg.Bucket, endpoint: cfg.Endpoint}
}

// NewKey is an opaque name for new contents. It says nothing about the file, its owner or its place.
func NewKey() string { return "objects/" + uuid.Must(uuid.NewV7()).String() }

// Ready makes sure the bucket exists. It is private: nothing in it can be read without the store's keys, which
// only Drive's server holds. A store that is still starting answers "unavailable" for a few seconds, which is
// waited out until ctx ends.
func (s *Store) Ready(ctx context.Context) error {
	for {
		err := s.ensureBucket(ctx)
		var re *awshttp.ResponseError
		if err == nil || !errors.As(err, &re) || re.HTTPStatusCode() != http.StatusServiceUnavailable {
			return err
		}
		select {
		case <-ctx.Done():
			return err
		case <-time.After(time.Second):
		}
	}
}

func (s *Store) ensureBucket(ctx context.Context) error {
	if _, err := s.s3.HeadBucket(ctx, &s3.HeadBucketInput{Bucket: &s.bucket}); err == nil {
		return nil
	}
	_, err := s.s3.CreateBucket(ctx, &s3.CreateBucketInput{Bucket: &s.bucket})
	var owned *types.BucketAlreadyOwnedByYou
	if errors.As(err, &owned) {
		return nil
	}
	return err
}

// Ping is a cheap check that the store answers, for readiness.
// Where is the store's address and bucket, for administrators. Never the keys.
func (s *Store) Where() (endpoint, bucket string) { return s.endpoint, s.bucket }

func (s *Store) Ping(ctx context.Context) error {
	_, err := s.s3.HeadBucket(ctx, &s3.HeadBucketInput{Bucket: &s.bucket})
	return err
}

// Checksum is the base64 SHA-256 the store checks a body against.
func Checksum(sum []byte) string { return base64.StdEncoding.EncodeToString(sum) }

// Begin starts an upload in parts.
func (s *Store) Begin(ctx context.Context, key string) (string, error) {
	out, err := s.s3.CreateMultipartUpload(ctx, &s3.CreateMultipartUploadInput{Bucket: &s.bucket, Key: &key, ChecksumAlgorithm: types.ChecksumAlgorithmSha256})
	if err != nil {
		return "", err
	}
	return *out.UploadId, nil
}

// Part streams one part to the store. The store refuses it when its contents do not match sum.
func (s *Store) Part(ctx context.Context, key, upload string, n int32, body io.Reader, size int64, sum []byte) (string, error) {
	out, err := s.s3.UploadPart(ctx, &s3.UploadPartInput{Bucket: &s.bucket, Key: &key, UploadId: &upload, PartNumber: aws.Int32(n),
		Body: body, ContentLength: aws.Int64(size), ChecksumSHA256: aws.String(Checksum(sum))}, streamed)
	if err != nil {
		return "", err
	}
	return *out.ETag, nil
}

type Part struct {
	N    int32
	ETag string
	Sum  []byte
}

// Complete joins the parts, then reads back the size the store holds, which must be the size expected.
func (s *Store) Complete(ctx context.Context, key, upload string, parts []Part, size int64) error {
	done := make([]types.CompletedPart, len(parts))
	for i, p := range parts {
		done[i] = types.CompletedPart{PartNumber: aws.Int32(p.N), ETag: aws.String(p.ETag), ChecksumSHA256: aws.String(Checksum(p.Sum))}
	}
	if _, err := s.s3.CompleteMultipartUpload(ctx, &s3.CompleteMultipartUploadInput{Bucket: &s.bucket, Key: &key, UploadId: &upload,
		MultipartUpload: &types.CompletedMultipartUpload{Parts: done}}); err != nil {
		return err
	}
	got, err := s.Size(ctx, key)
	if err != nil {
		return err
	}
	if got != size {
		_ = s.Delete(ctx, key)
		return fmt.Errorf("storage: the store holds %d bytes of %d", got, size)
	}
	return nil
}

// Abort throws an unfinished upload away, with the parts already kept.
func (s *Store) Abort(ctx context.Context, key, upload string) error {
	_, err := s.s3.AbortMultipartUpload(ctx, &s3.AbortMultipartUploadInput{Bucket: &s.bucket, Key: &key, UploadId: &upload})
	if missing(err) {
		return nil
	}
	return err
}

// Put stores a small body in one request (an empty file, or one smaller than a part).
func (s *Store) Put(ctx context.Context, key string, body io.Reader, size int64, sum []byte) error {
	if _, err := s.s3.PutObject(ctx, &s3.PutObjectInput{Bucket: &s.bucket, Key: &key, Body: body, ContentLength: aws.Int64(size),
		ChecksumSHA256: aws.String(Checksum(sum))}, streamed); err != nil {
		return err
	}
	got, err := s.Size(ctx, key)
	if err == nil && got != size {
		_ = s.Delete(ctx, key)
		err = fmt.Errorf("storage: the store holds %d bytes of %d", got, size)
	}
	return err
}

func (s *Store) Size(ctx context.Context, key string) (int64, error) {
	out, err := s.s3.HeadObject(ctx, &s3.HeadObjectInput{Bucket: &s.bucket, Key: &key})
	if missing(err) {
		return 0, ErrNotFound
	}
	if err != nil {
		return 0, err
	}
	return aws.ToInt64(out.ContentLength), nil
}

// Object is contents being read. Body must be closed.
type Object struct {
	Body   io.ReadCloser
	Length int64  // of what Body holds
	Range  string // "bytes a-b/size" when a range was asked for
}

// Get reads an object, or the byte range of it ("bytes=a-b", as a browser asks) when one is given.
func (s *Store) Get(ctx context.Context, key, byteRange string) (*Object, error) {
	in := &s3.GetObjectInput{Bucket: &s.bucket, Key: &key}
	if byteRange != "" {
		in.Range = aws.String(byteRange)
	}
	out, err := s.s3.GetObject(ctx, in)
	if missing(err) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &Object{Body: out.Body, Length: aws.ToInt64(out.ContentLength), Range: aws.ToString(out.ContentRange)}, nil
}

// Copy makes a second object with the same contents. The store copies it itself; a store that can't is read and
// written again through this server, in parts, never whole.
func (s *Store) Copy(ctx context.Context, from, to string, size int64) error {
	src := s.bucket + "/" + from
	if size <= 5<<30 {
		_, err := s.s3.CopyObject(ctx, &s3.CopyObjectInput{Bucket: &s.bucket, Key: &to, CopySource: &src})
		if err == nil {
			return nil
		}
		var api smithy.APIError
		if !errors.As(err, &api) || (api.ErrorCode() != "NotImplemented" && api.ErrorCode() != "InvalidRequest") {
			return err
		}
	}
	return s.copyThrough(ctx, from, to, size)
}

func (s *Store) copyThrough(ctx context.Context, from, to string, size int64) error {
	if size == 0 {
		sum := sha256.Sum256(nil)
		return s.Put(ctx, to, bytes.NewReader(nil), 0, sum[:])
	}
	upload, err := s.Begin(ctx, to)
	if err != nil {
		return err
	}
	var parts []Part
	for off, n := int64(0), int32(1); off < size; off, n = off+PartSize, n+1 {
		part, err := s.readPart(ctx, from, off, min(off+PartSize, size)-1)
		if err == nil {
			sum := sha256.Sum256(part)
			var tag string
			if tag, err = s.Part(ctx, to, upload, n, bytes.NewReader(part), int64(len(part)), sum[:]); err == nil {
				parts = append(parts, Part{N: n, ETag: tag, Sum: sum[:]})
				continue
			}
		}
		_ = s.Abort(ctx, to, upload)
		return err
	}
	return s.Complete(ctx, to, upload, parts, size)
}

// readPart holds one part in memory, never more.
func (s *Store) readPart(ctx context.Context, key string, first, last int64) ([]byte, error) {
	obj, err := s.Get(ctx, key, fmt.Sprintf("bytes=%d-%d", first, last))
	if err != nil {
		return nil, err
	}
	defer obj.Body.Close()
	return io.ReadAll(io.LimitReader(obj.Body, PartSize))
}

func (s *Store) Delete(ctx context.Context, key string) error {
	_, err := s.s3.DeleteObject(ctx, &s3.DeleteObjectInput{Bucket: &s.bucket, Key: &key})
	if missing(err) {
		return nil
	}
	return err
}

// Pending is an upload in parts that was started and never finished or thrown away.
type Pending struct {
	Key, Upload string
	Started     time.Time
}

// Unfinished lists uploads in parts that were started before the given time.
func (s *Store) Unfinished(ctx context.Context, before time.Time) ([]Pending, error) {
	var out []Pending
	p := s3.NewListMultipartUploadsPaginator(s.s3, &s3.ListMultipartUploadsInput{Bucket: &s.bucket})
	for p.HasMorePages() {
		page, err := p.NextPage(ctx)
		if err != nil {
			return nil, err
		}
		for _, u := range page.Uploads {
			if u.Initiated != nil && u.Initiated.Before(before) {
				out = append(out, Pending{Key: aws.ToString(u.Key), Upload: aws.ToString(u.UploadId), Started: *u.Initiated})
			}
		}
	}
	return out, nil
}

// Keys calls each with every key the store holds, oldest pages first, for reconciliation with the database.
func (s *Store) Keys(ctx context.Context, each func(key string, size int64, changed time.Time) error) error {
	p := s3.NewListObjectsV2Paginator(s.s3, &s3.ListObjectsV2Input{Bucket: &s.bucket, Prefix: aws.String("objects/")})
	for p.HasMorePages() {
		page, err := p.NextPage(ctx)
		if err != nil {
			return err
		}
		for _, o := range page.Contents {
			if err := each(aws.ToString(o.Key), aws.ToInt64(o.Size), aws.ToTime(o.LastModified)); err != nil {
				return err
			}
		}
	}
	return nil
}

// streamed lets a body be sent as it arrives, without reading it twice to sign it: the SHA-256 sent with it, which
// the store checks, is what protects the contents. Requests are still signed.
func streamed(o *s3.Options) {
	o.APIOptions = append(o.APIOptions, v4.SwapComputePayloadSHA256ForUnsignedPayloadMiddleware)
}

// Refused tells whether the store refused contents that did not match their checksum or length.
func Refused(err error) bool {
	var api smithy.APIError
	if !errors.As(err, &api) {
		return false
	}
	switch api.ErrorCode() {
	case "BadDigest", "InvalidDigest", "XAmzContentChecksumMismatch", "XAmzContentSHA256Mismatch", "IncompleteBody", "InvalidPart", "EntityTooSmall":
		return true
	}
	return false
}

// Unsatisfiable tells whether a range asked for lies outside the object.
func Unsatisfiable(err error) bool {
	var api smithy.APIError
	return errors.As(err, &api) && api.ErrorCode() == "InvalidRange"
}

func missing(err error) bool {
	var api smithy.APIError
	return errors.As(err, &api) && (api.ErrorCode() == "NoSuchKey" || api.ErrorCode() == "NotFound" || api.ErrorCode() == "NoSuchUpload")
}
