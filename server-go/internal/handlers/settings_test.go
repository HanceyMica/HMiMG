package handlers

import (
	"encoding/json"
	"testing"
)

// 设置项解析：数值与布尔值兼容数字、字符串两种提交方式，非法输入返回 false
func TestParseSettingInt(t *testing.T) {
	cases := []struct {
		in   interface{}
		want int
		ok   bool
	}{
		{float64(10), 10, true},
		{"100", 100, true},
		{" 7 ", 7, true},
		{"abc", 0, false},
		{float64(2.5), 0, false},
		{nil, 0, false},
	}
	for _, c := range cases {
		got, ok := parseSettingInt(c.in)
		if got != c.want || ok != c.ok {
			t.Errorf("parseSettingInt(%v) = %d, %v; want %d, %v", c.in, got, ok, c.want, c.ok)
		}
	}
}

func TestParseSettingBool(t *testing.T) {
	cases := []struct {
		in   interface{}
		want bool
		ok   bool
	}{
		{true, true, true},
		{"true", true, true},
		{"FALSE", false, true},
		{"yes", true, true},
		{"no", false, true},
		{"maybe", false, false},
		{float64(1), false, false},
	}
	for _, c := range cases {
		got, ok := parseSettingBool(c.in)
		if got != c.want || ok != c.ok {
			t.Errorf("parseSettingBool(%v) = %v, %v; want %v, %v", c.in, got, ok, c.want, c.ok)
		}
	}
}

// 前端以 JSON 对象提交设置，提交前的类型与解析结果一致
func TestSettingsJSONDecodeAndParse(t *testing.T) {
	var req updateSettingsRequest
	if err := json.Unmarshal([]byte(`{"max_users":"12","allow_registration":"false","website_title":"Gallery","default_language":"en"}`), &req); err != nil {
		t.Fatal(err)
	}
	if n, ok := parseSettingInt(req.MaxUsers); !ok || n != 12 {
		t.Fatalf("max_users = %d, %v", n, ok)
	}
	if b, ok := parseSettingBool(req.AllowRegistration); !ok || b {
		t.Fatalf("allow_registration = %v, %v", b, ok)
	}
	if !allowedLanguages["en"] || allowedLanguages["fr"] {
		t.Fatal("only languages that ship with the frontend are accepted")
	}
}
