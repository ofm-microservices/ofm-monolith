package config

import (
	"context"
	"log"
	"os"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"
)

// InitS3Client configures the monolith's object storage client. When RustFS is
// configured, it uses explicit local credentials and path-style S3 requests;
// without a RustFS endpoint it preserves the AWS SDK default configuration.
func InitS3Client() *s3.Client {
	region := strings.TrimSpace(os.Getenv("RUSTFS_REGION"))
	if region == "" {
		region = strings.TrimSpace(os.Getenv("AWS_REGION"))
	}
	endpoint := strings.TrimRight(strings.TrimSpace(os.Getenv("RUSTFS_ENDPOINT")), "/")
	if endpoint != "" && region == "" {
		region = "us-east-1"
	}

	loadOptions := []func(*awsconfig.LoadOptions) error{
		awsconfig.WithRegion(region),
	}
	if endpoint != "" {
		accessKey := strings.TrimSpace(os.Getenv("RUSTFS_ACCESS_KEY"))
		secretKey := strings.TrimSpace(os.Getenv("RUSTFS_SECRET_KEY"))
		if accessKey == "" || secretKey == "" {
			log.Fatal("RUSTFS_ACCESS_KEY and RUSTFS_SECRET_KEY are required when RUSTFS_ENDPOINT is set")
		}
		loadOptions = append(loadOptions, awsconfig.WithCredentialsProvider(
			credentials.NewStaticCredentialsProvider(accessKey, secretKey, ""),
		))
	}

	cfg, err := awsconfig.LoadDefaultConfig(context.Background(), loadOptions...)
	if err != nil {
		log.Fatalf("❌ Failed to load AWS config: %v", err)
		return nil
	}

	if endpoint != "" {
		return s3.NewFromConfig(cfg, func(options *s3.Options) {
			options.BaseEndpoint = aws.String(endpoint)
			options.UsePathStyle = true
		})
	}

	return s3.NewFromConfig(cfg)
}
