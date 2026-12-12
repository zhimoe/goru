package browser

import (
	"strings"
	"testing"
)

func TestBrowserSessionNameScopesLabels(t *testing.T) {
	name := browserSessionName("instance-a", "session-a", "")
	if !strings.HasPrefix(name, "goru-") || len(name) != len("goru-")+32 {
		t.Fatalf("unexpected default browser name %q", name)
	}
	if browserSessionName("instance-a", "session-a", "") != name {
		t.Fatal("same Goru session must keep its browser between calls")
	}
	if browserSessionName("instance-b", "session-a", "") == name || browserSessionName("instance-a", "session-b", "") == name {
		t.Fatal("different instances or Goru sessions shared their default browser")
	}
	label := "shared"
	if browserSessionName("instance-a", "session-a", label) == browserSessionName("instance-a", "session-b", label) {
		t.Fatal("explicit labels must also be scoped to the Goru session")
	}
}
