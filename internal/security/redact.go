package security

import (
	"regexp"
	"strings"
	"sync"
)

var secretPatterns = []*regexp.Regexp{
	regexp.MustCompile(`sk-ant-[A-Za-z0-9\-_]{16,}`),
	regexp.MustCompile(`sk-[A-Za-z0-9\-_]{20,}`),
	regexp.MustCompile(`AKIA[0-9A-Z]{16}`),
	regexp.MustCompile(`gh[pousr]_[A-Za-z0-9]{20,}`),
	regexp.MustCompile(`github_pat_[A-Za-z0-9_]{20,}`),
	regexp.MustCompile(`(?i)(bearer\s+)[A-Za-z0-9\-._~+/]+=*`),
	regexp.MustCompile(`-----BEGIN [A-Z ]*PRIVATE KEY-----[\s\S]*?-----END [A-Z ]*PRIVATE KEY-----`),
}

// Redactor scrubs known secret values and common credential patterns from text and maps.
type Redactor struct {
	mu      sync.RWMutex
	secrets []string
}

func NewRedactor(secrets ...string) *Redactor {
	r := &Redactor{}
	r.AddSecrets(secrets...)
	return r
}

func (r *Redactor) AddSecrets(values ...string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, v := range values {
		v = strings.TrimSpace(v)
		if len(v) >= 8 {
			r.secrets = append(r.secrets, v)
		}
	}
}

// RedactString replaces secrets with [REDACTED] and returns whether any redaction occurred.
func (r *Redactor) RedactString(s string) (string, bool) {
	if s == "" {
		return s, false
	}
	orig := s
	r.mu.RLock()
	for _, sec := range r.secrets {
		if strings.Contains(s, sec) {
			s = strings.ReplaceAll(s, sec, "[REDACTED]")
		}
	}
	r.mu.RUnlock()

	for i, pat := range secretPatterns {
		if i == 5 { // Bearer token keeps prefix
			s = pat.ReplaceAllString(s, "${1}[REDACTED]")
		} else {
			s = pat.ReplaceAllString(s, "[REDACTED]")
		}
	}
	return s, s != orig
}

// RedactMap recursively scrubs string values in a map.
func (r *Redactor) RedactMap(m map[string]any) map[string]any {
	if m == nil {
		return nil
	}
	out := make(map[string]any, len(m))
	for k, v := range m {
		switch val := v.(type) {
		case string:
			redacted, _ := r.RedactString(val)
			out[k] = redacted
		case map[string]any:
			out[k] = r.RedactMap(val)
		default:
			out[k] = v
		}
	}
	return out
}

// FrameUntrusted wraps external tool/web/MCP/plugin outputs to mitigate indirect prompt injection.
func FrameUntrusted(source, content string) string {
	return "<untrusted-data source=\"" + strings.ReplaceAll(source, `"`, "") + "\">\n" + content + "\n</untrusted-data>"
}

// StripUntrustedFrame removes an outer <untrusted-data> wrapper when an already-tainted
// container (such as codemode) needs raw structured output from an inner tool call.
func StripUntrustedFrame(content string) string {
	if !strings.HasPrefix(content, "<untrusted-data ") || !strings.HasSuffix(content, "\n</untrusted-data>") {
		return content
	}
	if idx := strings.Index(content, ">\n"); idx > 0 {
		return strings.TrimSuffix(content[idx+2:], "\n</untrusted-data>")
	}
	return content
}
