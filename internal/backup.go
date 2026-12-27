package internal

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/tokuhirom/blog4/internal/sobs"
)

func StartBackup(config *Config, s3client *sobs.SobsClient) {
	slog.Info("Start taking backup")
	time.AfterFunc(1*time.Second, func() {
		takeBackup(config, s3client)
	})
	ticker := time.NewTicker(24 * time.Hour)
	defer ticker.Stop()
	for range ticker.C {
		takeBackup(config, s3client)
	}
}

func takeBackup(config *Config, s3client *sobs.SobsClient) {
	slog.Info("takeBackup")

	// Generate dump file path
	date := time.Now()
	dumpFileName := fmt.Sprintf("/tmp/blog3-backup-%s.sql", date.Format("2006-01-02T15-04-05"))
	encryptedFileName := dumpFileName + ".enc"
	slog.Info("mariadb-dump file name", slog.String("filename", dumpFileName))

	// Registered before dumping so that a partial plaintext dump is removed on failure too.
	defer func(name string) {
		err := os.Remove(name)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			slog.Error("Error removing dump file", slog.String("file", name), slog.Any("error", err))
		}
	}(dumpFileName)
	if err := dumpDatabase(config, dumpFileName); err != nil {
		slog.Error("Error taking database dump", slog.Any("error", err))
		return
	}

	// Encrypt the dump file
	if err := encryptFile(dumpFileName, encryptedFileName, config.BackupEncryptionKey); err != nil {
		slog.Error("Error encrypting dump file", slog.Any("error", err))
		return
	}
	slog.Info("Encrypted file created", slog.String("file", encryptedFileName))
	defer func(name string) {
		err := os.Remove(name)
		if err != nil {
			slog.Error("Error removing encrypted file", slog.String("file", name), slog.Any("error", err))
		}
	}(encryptedFileName)

	// Upload file to S3
	slog.Info("Uploading file to S3", slog.String("file", encryptedFileName))
	fileContent, err := os.ReadFile(encryptedFileName)
	if err != nil {
		slog.Error("Error reading encrypted file", slog.Any("error", err))
		return
	}

	err = s3client.PutObjectToBackupBucket(
		context.Background(),
		filepath.Base(encryptedFileName),
		"application/octet-stream",
		int64(len(fileContent)),
		bytes.NewReader(fileContent))
	if err != nil {
		slog.Error("Error uploading file to S3", slog.Any("error", err))
		return
	}
	slog.Info("File uploaded to S3", slog.String("file", encryptedFileName))

	// Delete old backup files (keep only last 7 days)
	err = s3client.DeleteOldBackups(context.Background(), 7)
	if err != nil {
		slog.Error("Error deleting old backups", slog.Any("error", err))
		// Don't return - this is not a critical error
	}

	// Clean up temporary files
	slog.Info("Removing temporary files", slog.String("dump_file", dumpFileName), slog.String("encrypted_file", encryptedFileName))
}

// dumpDatabase writes a plaintext dump of the database to dumpFileName.
func dumpDatabase(config *Config, dumpFileName string) (err error) {
	dumpFile, err := os.OpenFile(dumpFileName, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return fmt.Errorf("failed to create dump file: %w", err)
	}
	defer func() {
		if closeErr := dumpFile.Close(); err == nil && closeErr != nil {
			err = fmt.Errorf("failed to close dump file: %w", closeErr)
		}
	}()

	var args []string
	if config.LocalDev {
		args = append(args, "--skip-ssl")
	}
	args = append(args,
		"--host="+config.DBHostname,
		fmt.Sprintf("--port=%d", config.DBPort),
		"--user="+config.DBUser,
		// Do not move this to MYSQL_PWD: since MariaDB 11.4 the client silently
		// turns off TLS certificate verification when no password option is given.
		"--password="+config.DBPassword,
		config.DBName,
	)
	cmd := exec.Command("mariadb-dump", args...)
	cmd.Stdout = dumpFile
	return runCommand(cmd)
}

// encryptFile encrypts inFile into outFile with openssl.
func encryptFile(inFile, outFile, key string) error {
	cmd := exec.Command("openssl", "enc", "-aes-256-cbc", "-salt",
		"-in", inFile, "-out", outFile, "-pass", "env:BLOG4_BACKUP_PASS")
	cmd.Env = append(os.Environ(), "BLOG4_BACKUP_PASS="+key)
	return runCommand(cmd)
}

// runCommand runs cmd and reports its stderr on failure. The error must never
// contain cmd.Args or cmd.Env, because they carry credentials and errors are logged.
func runCommand(cmd *exec.Cmd) error {
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("%s failed: %w, stderr=%s",
			filepath.Base(cmd.Path), err, strings.TrimSpace(stderr.String()))
	}
	return nil
}
