package sobs

import (
	"context"
	"fmt"
	"io"
	"log/slog"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"
)

type SobsClient struct {
	s3Client                *s3.Client
	s3AttachmentsBucketName string
}

func NewSobsClient(s3AccessKeyId, s3SecretAccessKey, s3Region, s3AttachmentsBucketName, s3Endpoint string, useSSL bool) (*SobsClient, error) {
	if s3AccessKeyId == "" || s3SecretAccessKey == "" {
		return nil, fmt.Errorf("S3 credentials are not set: access key ID or secret access key is empty")
	}

	slog.Info("Creating S3 client", slog.String("endpoint", s3Endpoint), slog.Bool("useSSL", useSSL))

	protocol := "https"
	if !useSSL {
		protocol = "http"
	}
	endpointURL := fmt.Sprintf("%s://%s", protocol, s3Endpoint)

	s3Client := s3.New(s3.Options{
		Region: s3Region,
		Credentials: credentials.NewStaticCredentialsProvider(
			s3AccessKeyId,
			s3SecretAccessKey,
			"",
		),
		BaseEndpoint: aws.String(endpointURL),
		UsePathStyle: true,
	})

	return &SobsClient{
		s3Client:                s3Client,
		s3AttachmentsBucketName: s3AttachmentsBucketName,
	}, nil
}

func (c *SobsClient) PutObjectToAttachmentBucket(ctx context.Context, key string, contentType string, contentLength int64, body io.Reader) error {
	_, err := c.s3Client.PutObject(ctx, &s3.PutObjectInput{
		Bucket:        aws.String(c.s3AttachmentsBucketName),
		Key:           aws.String(key),
		Body:          body,
		ContentType:   aws.String(contentType),
		ContentLength: aws.Int64(contentLength),
	})
	if err != nil {
		return fmt.Errorf("failed to put object to attachment bucket %s with key %s: %w", c.s3AttachmentsBucketName, key, err)
	}

	return nil
}
