package handlers

import (
	"testing"
)

func TestSanitizeUploadPath(t *testing.T) {
	cases := []struct {
		name    string
		raw     string
		wantErr bool
	}{
		{"normal filename", "1234-photo.jpg", false},
		{"nested subdirectory", "2026/12/photo.jpg", false},
		{"leading slash stripped", "/1234-photo.jpg", false},
		{"whitespace trimmed", "  1234-photo.jpg  ", false},
		{"empty", "", true},
		{"only spaces", "   ", true},
		{"only slash", "/", true},
		{"dot", ".", true},
		{"parent traversal", "..", true},
		{"traversal prefix", "../secret.txt", true},
		{"nested traversal", "a/../../secret.txt", true},
		{"windows abs path", `C:\Users\secret.txt`, true},
		{"backslash traversal", `..\..\secret.txt`, true},
		{"backslash in filename", `2026\12\photo.jpg`, true},
		{"traversal in middle", "a/../..", true},
		{"install lock file", ".installed.lock", true},
		{"hidden file in subdirectory", "2026/12/.write_test", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := sanitizeUploadPath(tc.raw)
			if (err != nil) != tc.wantErr {
				t.Errorf("sanitizeUploadPath(%q) error = %v, wantErr %v", tc.raw, err, tc.wantErr)
			}
		})
	}
}

func TestValidateUsername(t *testing.T) {
	cases := []struct {
		name    string
		input   string
		wantErr bool
	}{
		{"normal ascii", "alice", false},
		{"with digits and symbols", "user_01-x", false},
		{"chinese", "张三", false},
		{"japanese", "ハル", false},
		{"too short", "a", true},
		{"empty", "", true},
		{"spaces only", "   ", true},
		{"contains space", "ab cd", true},
		{"illegal char", "ab@cd", true},
		{"sql injection attempt", "admin'--", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			msg := validateUsername(tc.input)
			if (msg != "") != tc.wantErr {
				t.Errorf("validateUsername(%q) = %q, wantErr %v", tc.input, msg, tc.wantErr)
			}
		})
	}
}

func TestValidateUsernameMaxLength(t *testing.T) {
	long := make([]rune, 65)
	for i := range long {
		long[i] = 'a'
	}
	if msg := validateUsername(string(long)); msg == "" {
		t.Error("65-char username should be rejected")
	}
	ok := make([]rune, 64)
	for i := range ok {
		ok[i] = 'a'
	}
	if msg := validateUsername(string(ok)); msg != "" {
		t.Errorf("64-char username should pass, got %q", msg)
	}
}
