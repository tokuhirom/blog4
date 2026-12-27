package internal

import (
	"bytes"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const (
	testDBPassword    = "db-p@ss'$HOME;word"
	testEncryptionKey = "enc-k\"ey $(id) `id`"
)

// installFakeCommand puts a shell script named name at the front of PATH.
func installFakeCommand(t *testing.T, name, script string) {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\n"+script+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

func captureLog(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	original := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
	t.Cleanup(func() { slog.SetDefault(original) })
	return &buf
}

func testBackupConfig() *Config {
	return &Config{
		DBHostname:          "db.example.com",
		DBPort:              4000,
		DBUser:              "blog",
		DBPassword:          testDBPassword,
		DBName:              "blog4",
		BackupEncryptionKey: testEncryptionKey,
	}
}

func TestTakeBackupFailureDoesNotLogSecrets(t *testing.T) {
	tests := []struct {
		name       string
		dump       string
		openssl    string
		wantStderr string
	}{
		{"dump fails", "echo 'Got error: 1045' >&2; exit 2", "exit 0", "Got error: 1045"},
		{"encryption fails", "echo 'SELECT 1;'", "echo 'bad decrypt' >&2; exit 1", "bad decrypt"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			installFakeCommand(t, "mariadb-dump", tt.dump)
			installFakeCommand(t, "openssl", tt.openssl)
			logs := captureLog(t)

			// Both cases fail before the upload, so the S3 client is never used.
			takeBackup(testBackupConfig(), nil)

			got := logs.String()
			if !strings.Contains(got, tt.wantStderr) {
				t.Errorf("log should contain the cause %q: %s", tt.wantStderr, got)
			}
			// Fragments without characters that the log handler would escape.
			for _, secret := range []string{"db-p@ss", "enc-k", "--password", "BLOG4_BACKUP_PASS"} {
				if strings.Contains(got, secret) {
					t.Errorf("log must not contain %q: %s", secret, got)
				}
			}
		})
	}
}

func TestDumpDatabase(t *testing.T) {
	installFakeCommand(t, "mariadb-dump", `printf '%s\n' "$@"`)
	dumpFile := filepath.Join(t.TempDir(), "dump.sql")

	if err := dumpDatabase(testBackupConfig(), dumpFile); err != nil {
		t.Fatal(err)
	}

	got, err := os.ReadFile(dumpFile)
	if err != nil {
		t.Fatal(err)
	}
	want := "--host=db.example.com\n--port=4000\n--user=blog\n--password=" + testDBPassword + "\nblog4\n"
	if string(got) != want {
		t.Errorf("arguments = %q, want %q", got, want)
	}
	info, err := os.Stat(dumpFile)
	if err != nil {
		t.Fatal(err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Errorf("dump file permission = %o, want 600", perm)
	}
}

func TestEncryptFileRoundTrip(t *testing.T) {
	if _, err := exec.LookPath("openssl"); err != nil {
		t.Skip("openssl is not installed")
	}
	dir := t.TempDir()
	plain := filepath.Join(dir, "dump.sql")
	encrypted := plain + ".enc"
	if err := os.WriteFile(plain, []byte("SELECT 1;\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	if err := encryptFile(plain, encrypted, testEncryptionKey); err != nil {
		t.Fatal(err)
	}

	// Decrypt the way an operator would when restoring a backup.
	got, err := exec.Command("openssl", "enc", "-d", "-aes-256-cbc",
		"-in", encrypted, "-pass", "pass:"+testEncryptionKey).Output()
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "SELECT 1;\n" {
		t.Errorf("decrypted = %q", got)
	}
}
