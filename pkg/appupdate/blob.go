package appupdate

import (
	"context"
	"errors"
	"io"
	"net/http"

	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"

	"github.com/openimsdk/chat/pkg/common/config"
)

// ErrNotFound is an object that is not in the bucket.
var ErrNotFound = errors.New("app update: not in storage")

// Blobs keeps update assets in their own MinIO bucket, each named by the hex SHA-256 of its
// content, so an asset is stored once however many updates use it and is never overwritten.
type Blobs struct {
	client *minio.Client
	bucket string
}

// BlobConfig is where the bucket is.
type BlobConfig struct {
	Endpoint  string // host:port
	AccessKey string
	SecretKey string
	Bucket    string
	Secure    bool
}

// OpenStorage opens the bucket app-update.yml names; nil when app updates are off.
func OpenStorage(ctx context.Context, cfg *config.AppUpdate) (*Blobs, error) {
	if !cfg.Enable {
		return nil, nil
	}
	return NewBlobs(ctx, BlobConfig{
		Endpoint:  cfg.Storage.Endpoint,
		AccessKey: cfg.Storage.AccessKeyID,
		SecretKey: cfg.Storage.SecretAccessKey,
		Bucket:    cfg.Storage.Bucket,
		Secure:    cfg.Storage.Secure,
	})
}

func NewBlobs(ctx context.Context, cfg BlobConfig) (*Blobs, error) {
	if cfg.Endpoint == "" || cfg.Bucket == "" {
		return nil, errors.New("app update storage: endpoint and bucket are required")
	}
	client, err := minio.New(cfg.Endpoint, &minio.Options{
		Creds:  credentials.NewStaticV4(cfg.AccessKey, cfg.SecretKey, ""),
		Secure: cfg.Secure,
	})
	if err != nil {
		return nil, err
	}
	exists, err := client.BucketExists(ctx, cfg.Bucket)
	if err != nil {
		return nil, err
	}
	if !exists {
		// Private: assets are read through the chat API, which knows which keys are real.
		if err := client.MakeBucket(ctx, cfg.Bucket, minio.MakeBucketOptions{}); err != nil {
			return nil, err
		}
	}
	return &Blobs{client: client, bucket: cfg.Bucket}, nil
}

func objectName(key string) string { return "assets/" + key }

// Has says whether an asset is stored.
func (b *Blobs) Has(ctx context.Context, key string) (bool, error) {
	_, err := b.client.StatObject(ctx, b.bucket, objectName(key), minio.StatObjectOptions{})
	if err == nil {
		return true, nil
	}
	if minio.ToErrorResponse(err).StatusCode == http.StatusNotFound {
		return false, nil
	}
	return false, err
}

// Put stores an asset under its key (the caller has checked the key is its hash).
func (b *Blobs) Put(ctx context.Context, key, contentType string, r io.Reader, size int64) error {
	return b.put(ctx, objectName(key), contentType, r, size)
}

func (b *Blobs) put(ctx context.Context, name, contentType string, r io.Reader, size int64) error {
	_, err := b.client.PutObject(ctx, b.bucket, name, r, size, minio.PutObjectOptions{ContentType: contentType})
	return err
}

// get opens an object; ErrNotFound when there is none.
func (b *Blobs) get(ctx context.Context, name string) (*minio.Object, minio.ObjectInfo, error) {
	obj, err := b.client.GetObject(ctx, b.bucket, name, minio.GetObjectOptions{})
	if err != nil {
		return nil, minio.ObjectInfo{}, err
	}
	info, err := obj.Stat()
	if err != nil {
		_ = obj.Close()
		if minio.ToErrorResponse(err).StatusCode == http.StatusNotFound {
			return nil, info, ErrNotFound
		}
		return nil, info, err
	}
	return obj, info, nil
}

// Blob is a stored asset being read.
type Blob struct {
	io.ReadCloser
	Size        int64
	ContentType string
}

// Get opens an asset; ErrNotFound when there is none.
func (b *Blobs) Get(ctx context.Context, key string) (*Blob, error) {
	obj, info, err := b.get(ctx, objectName(key))
	if err != nil {
		return nil, err
	}
	return &Blob{ReadCloser: obj, Size: info.Size, ContentType: info.ContentType}, nil
}

// Desktop builds and their electron-updater feed (latest-mac.yml and the like) are kept under
// desktop/<channel>/<file>. Unlike assets they are named by release and can be replaced.
func desktopObject(channel, file string) string { return "desktop/" + channel + "/" + file }

// PutDesktop stores one desktop release file.
func (b *Blobs) PutDesktop(ctx context.Context, channel, file, contentType string, r io.Reader, size int64) error {
	return b.put(ctx, desktopObject(channel, file), contentType, r, size)
}

// GetDesktop opens a desktop release file for reading with ranges; ErrNotFound when there is none.
func (b *Blobs) GetDesktop(ctx context.Context, channel, file string) (*minio.Object, minio.ObjectInfo, error) {
	return b.get(ctx, desktopObject(channel, file))
}
