package security

import (
	"strings"
	"testing"
)

func TestEgressPolicy(t *testing.T) {
	policy, err := NewEgressPolicy([]string{"Example.com", "*.trusted.test"}, []string{"blocked.test", "*.evil.test"})
	if err != nil {
		t.Fatal(err)
	}
	allowed := []string{"example.com", "api.example.com?no", "a.trusted.test", "trusted.test"}
	_ = allowed
	for _, raw := range []string{"https://example.com/x", "https://a.trusted.test/y", "https://trusted.test/z"} {
		if _, err := policy.CheckURL(raw); err != nil {
			t.Errorf("expected allowed %s: %v", raw, err)
		}
	}
	for _, raw := range []string{"https://api.example.com/x", "https://sub.blocked.test/", "https://x.evil.test/", "https://evil.test/", "https://user:pass@example.com/", "ftp://example.com/"} {
		if _, err := policy.CheckURL(raw); err == nil {
			t.Errorf("expected denied %s", raw)
		}
	}
	denyOnly, err := NewEgressPolicy(nil, []string{"*.evil.test"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := denyOnly.CheckURL("https://example.org/"); err != nil {
		t.Fatal(err)
	}
	if _, err := denyOnly.CheckURL("https://x.evil.test/"); err == nil || !strings.Contains(err.Error(), "deny") {
		t.Fatalf("deny error = %v", err)
	}
	if err := DenyAllEgress().CheckHost("example.com"); err == nil {
		t.Fatal("deny-all allowed host")
	}
	for _, bad := range []string{"", "*", "*.", "http://x", "a/b", "a:b", "-bad.test", "foo..bar"} {
		if _, err := NewEgressPolicy([]string{bad}, nil); err == nil {
			t.Errorf("accepted invalid rule %q", bad)
		}
	}
}

func TestEgressPolicyCheckHostPort(t *testing.T) {
	policy, err := NewEgressPolicy([]string{"example.com"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, host := range []string{"example.com:443", "EXAMPLE.COM.", "[example.com]:8443"} {
		if err := policy.CheckHost(host); err != nil {
			t.Errorf("CheckHost(%q): %v", host, err)
		}
	}
	if err := policy.CheckHost("other.test:443"); err == nil {
		t.Fatal("allowed unrelated host")
	}
}
