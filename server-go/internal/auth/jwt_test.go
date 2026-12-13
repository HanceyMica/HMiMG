package auth

import (
	"testing"

	"hmimg-server-go/internal/models"

	"github.com/golang-jwt/jwt/v5"
)

const testSecret = "test-secret-key-16chars"

// signWithMethod 以指定算法签发令牌（仅测试用，用于验证算法白名单）
func signWithMethod(alg string, claims Claims, secret string) (string, error) {
	var method jwt.SigningMethod
	switch alg {
	case "HS256":
		method = jwt.SigningMethodHS256
	case "HS384":
		method = jwt.SigningMethodHS384
	case "HS512":
		method = jwt.SigningMethodHS512
	default:
		method = jwt.SigningMethodHS256
	}
	return jwt.NewWithClaims(method, claims).SignedString([]byte(secret))
}

func TestSignAndParseToken(t *testing.T) {
	user := models.User{ID: 42, Username: "alice", Role: "user", TokenVersion: 3}

	token, err := SignToken(user, testSecret)
	if err != nil {
		t.Fatalf("SignToken failed: %v", err)
	}

	claims, err := ParseToken(token, testSecret)
	if err != nil {
		t.Fatalf("ParseToken failed: %v", err)
	}
	if claims.ID != 42 || claims.Username != "alice" || claims.Role != "user" || claims.TokenVersion != 3 {
		t.Errorf("claims mismatch: %+v", claims)
	}
}

func TestParseTokenRejectsWrongSecret(t *testing.T) {
	user := models.User{ID: 1, Username: "bob", Role: "admin"}
	token, err := SignToken(user, testSecret)
	if err != nil {
		t.Fatalf("SignToken failed: %v", err)
	}
	if _, err := ParseToken(token, "another-secret-16ch"); err == nil {
		t.Error("token signed with different secret should be rejected")
	}
}

// 使用 HS384 自行签发的令牌应被 WithValidMethods 拒绝（算法混淆防护）
func TestParseTokenRejectsWrongAlgorithm(t *testing.T) {
	claims := Claims{
		ID: 1, Username: "eve", Role: "admin",
	}
	token, err := signWithMethod("HS384", claims, testSecret)
	if err != nil {
		t.Fatalf("sign failed: %v", err)
	}
	if _, err := ParseToken(token, testSecret); err == nil {
		t.Error("HS384 token should be rejected, only HS256 is allowed")
	}
}

func TestParseTokenRejectsGarbage(t *testing.T) {
	for _, s := range []string{"", "garbage", "a.b.c"} {
		if _, err := ParseToken(s, testSecret); err == nil {
			t.Errorf("garbage token %q should be rejected", s)
		}
	}
}
