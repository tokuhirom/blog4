package internal

import (
	"strings"
)

type Config struct {
	LocalDev bool `env:"LOCAL_DEV" envDefault:"false"`

	Port int `env:"BLOG_PORT" envDefault:"9191"`

	DBUser     string `env:"DATABASE_USER"`
	DBPassword string `env:"DATABASE_PASSWORD"`
	DBHostname string `env:"DATABASE_HOST"`
	DBPort     int    `env:"DATABASE_PORT" envDefault:"3306"`
	DBName     string `env:"DATABASE_NAME" envDefault:"blog3"`

	AdminUser     string `env:"ADMIN_USER"   envDefault:"admin"`
	AdminPassword string `env:"ADMIN_PW"`

	AllowedOrigins []string `env:"ALLOWED_ORIGINS" envSeparator:","`

	HubUrls string `env:"HUB_URLS"`

	// Amazon Creators API. Version is shown with the credential in Associates Central.
	AmazonCreatorsCredentialID      string `env:"AMAZON_CREATORS_CREDENTIAL_ID"`
	AmazonCreatorsCredentialSecret  string `env:"AMAZON_CREATORS_CREDENTIAL_SECRET"`
	AmazonCreatorsCredentialVersion string `env:"AMAZON_CREATORS_CREDENTIAL_VERSION" envDefault:"3.3"`

	S3AccessKeyId           string `env:"S3_ACCESS_KEY_ID"`
	S3SecretAccessKey       string `env:"S3_SECRET_ACCESS_KEY"`
	S3Region                string `env:"S3_REGION" envDefault:"jp-north-1"`
	S3AttachmentsBucketName string `env:"S3_ATTACHMENTS_BUCKET_NAME" envDefault:"blog3-attachments"`
	S3BackupBucketName      string `env:"S3_BACKUP_BUCKET_NAME" envDefault:"blog3-backup"`
	S3Endpoint              string `env:"S3_ENDPOINT" envDefault:"s3.isk01.sakurastorage.jp"`
	S3AttachmentsBaseUrl    string `env:"S3_ATTACHMENTS_BASE_URL" envDefault:"https://blog-attachments.64p.org"`

	SiteBaseUrl string `env:"SITE_BASE_URL" envDefault:"https://blog.64p.org"`
	SiteName    string `env:"SITE_NAME" envDefault:"tokuhirom's blog"`

	BackupEncryptionKey string `env:"BACKUP_ENCRYPTION_KEY"`

	WebAccelGuard string `env:"WEBACCEL_GUARD"`

	// 9*60*60=32400 is JST
	TimeZoneOffset int `env:"TIMEZONE_OFFSET" envDefault:"32400"`

	// GitHub repository that holds the entries as files. The token needs only
	// read and write access to the contents of that repository.
	EntriesGitHubRepo   string `env:"ENTRIES_GITHUB_REPO"` // owner/name
	EntriesGitHubBranch string `env:"ENTRIES_GITHUB_BRANCH" envDefault:"main"`
	EntriesGitHubToken  string `env:"ENTRIES_GITHUB_TOKEN"`
	// EntriesDBPath is the SQLite file that holds a copy of that repository. When it is set,
	// public pages show the entries in the repository instead of those in the database.
	EntriesDBPath string `env:"ENTRIES_DB_PATH"`

	// EntriesSource selects where the entries live: "database" (MySQL) or "github". With "github"
	// the admin pages commit to that repository, and MySQL is not used at all.
	EntriesSource string `env:"ENTRIES_SOURCE" envDefault:"database"`

	// OG image generation
	OGImageEnabled  bool   `env:"OG_IMAGE_ENABLED" envDefault:"true"`
	OGImageFontPath string `env:"OG_IMAGE_FONT_PATH" envDefault:"/usr/share/fonts/opentype/ipafont-gothic/ipagp.ttf"`
}

// GetFeedUrl は公開しているフィードの URL を返す
func (c *Config) GetFeedUrl() string {
	return strings.TrimSuffix(c.SiteBaseUrl, "/") + "/feed"
}

// GetHubUrls は更新を通知する WebSub hub の URL を返す。
// ローカル開発では、明示的に設定しない限り公開 hub には通知しない。
func (c *Config) GetHubUrls() []string {
	if c.HubUrls != "" {
		return strings.Split(c.HubUrls, ",")
	}
	if c.LocalDev {
		return nil
	}
	return []string{
		"https://pubsubhubbub.appspot.com/",
		"https://pubsubhubbub.superfeedr.com/",
	}
}
