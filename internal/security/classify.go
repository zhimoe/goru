package security

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/zhimoe/mote/internal/config"
)

// normalizeCommandForCheck lowercases a shell command, strips simple quote and
// backslash obfuscation, and collapses whitespace.
func normalizeCommandForCheck(cmd string) string {
	var b strings.Builder
	b.Grow(len(cmd))
	prevSpace := true
	for _, r := range cmd {
		switch r {
		case '"', '\'', '\\':
			continue
		case ' ', '\t', '\r', '\n':
			if !prevSpace {
				b.WriteByte(' ')
				prevSpace = true
			}
		default:
			b.WriteRune(r)
			prevSpace = false
		}
	}
	return strings.ToLower(strings.TrimSpace(b.String()))
}

func skipCommandWrappers(toks []string) int {
	i := 0
	for i < len(toks) {
		t := toks[i]
		if slices.Contains([]string{"sudo", "env", "command", "nohup", "exec"}, t) {
			i++
			// Skip wrapper flags (e.g. `sudo -u root`, `env -i`) and KEY=VAL assignments.
			for i < len(toks) {
				if strings.HasPrefix(toks[i], "-") {
					flag := toks[i]
					i++
					if slices.Contains([]string{"-u", "-g", "-C", "-h", "-p", "-U"}, flag) && i < len(toks) {
						i++
					}
				} else if strings.Contains(toks[i], "=") && !strings.HasPrefix(toks[i], "=") {
					i++
				} else {
					break
				}
			}
			continue
		}
		if strings.Contains(t, "=") && !strings.HasPrefix(t, "=") {
			i++
			continue
		}
		break
	}
	return i
}

func splitCommandSegments(norm string) []string {
	return strings.FieldsFunc(norm, func(r rune) bool {
		return strings.ContainsRune(";&|()", r)
	})
}

func isDangerousRmTarget(raw string) bool {
	t := raw
	for strings.Contains(t, "//") {
		t = strings.ReplaceAll(t, "//", "/")
	}
	for len(t) > 1 && strings.HasSuffix(t, "/.") {
		t = t[:len(t)-2]
	}
	switch t {
	case "/", "/*", "~", "~/", "~/*", "$home", "$home/", "$home/*", "${home}", "${home}/", "${home}/*":
		return true
	}
	return false
}

func hasDestructiveRm(norm string) bool {
	for _, seg := range splitCommandSegments(norm) {
		toks := strings.Fields(seg)
		if len(toks) < 3 {
			continue
		}
		i := skipCommandWrappers(toks)
		if i >= len(toks) || (toks[i] != "rm" && !strings.HasSuffix(toks[i], "/rm")) {
			continue
		}
		var recursive, force, dangerousTarget bool
		for _, t := range toks[i+1:] {
			switch {
			case t == "--recursive":
				recursive = true
			case t == "--force":
				force = true
			case strings.HasPrefix(t, "-") && !strings.HasPrefix(t, "--"):
				if strings.ContainsRune(t, 'r') {
					recursive = true
				}
				if strings.ContainsRune(t, 'f') {
					force = true
				}
			default:
				if isDangerousRmTarget(t) {
					dangerousTarget = true
				}
			}
		}
		if recursive && force && dangerousTarget {
			return true
		}
	}
	return false
}

func hasDestructiveGit(norm string) (string, bool) {
	for _, seg := range splitCommandSegments(norm) {
		toks := strings.Fields(seg)
		i := skipCommandWrappers(toks)
		if i >= len(toks) || (toks[i] != "git" && !strings.HasSuffix(toks[i], "/git")) {
			continue
		}
		j := i + 1
		for j < len(toks) && strings.HasPrefix(toks[j], "-") {
			flag := toks[j]
			j++
			if slices.Contains([]string{"-c", "-C", "--git-dir", "--work-tree"}, flag) && j < len(toks) {
				j++
			}
		}
		if j >= len(toks) {
			continue
		}
		sub := toks[j]
		rest := toks[j+1:]
		switch sub {
		case "reset":
			if slices.Contains(rest, "--hard") {
				return "destructive `git reset --hard` discards uncommitted changes", true
			}
		case "clean":
			for _, r := range rest {
				if strings.HasPrefix(r, "-") && !strings.HasPrefix(r, "--") && strings.ContainsRune(r, 'f') && strings.ContainsRune(r, 'd') {
					return "destructive `git clean -fd` deletes untracked files", true
				}
			}
		case "push":
			if slices.Contains(rest, "--force") || slices.Contains(rest, "-f") {
				return "force-push rewrites remote repository history", true
			}
		case "checkout":
			if slices.Contains(rest, "--") && slices.Contains(rest, ".") {
				return "destructive `git checkout` discards working tree edits", true
			}
		}
	}
	return "", false
}

// classifyDestructiveCommand identifies destructive but non-catastrophic shell
// operations. Auto mode asks before running them; plan mode blocks them,
// and yolo skips the prompt unless an explicit rule or sensitive check matches.
func classifyDestructiveCommand(cmd string) (string, bool) {
	norm := normalizeCommandForCheck(cmd)
	if hasDestructiveRm(norm) {
		return "recursive forced deletion of root or home directory", true
	}
	if why, dangerous := hasDestructiveGit(norm); dangerous {
		return why, true
	}
	return "", false
}

var credentialCommandPatterns = []struct {
	pattern string
	reason  string
}{
	{"mcp-auth.json", "command accesses stored MCP OAuth tokens (`mcp-auth.json`)"},
	{"mcp-credentials", "command accesses stored MCP OAuth credentials (`mcp-credentials`)"},
	{"auth.json", "command accesses stored API credentials (`auth.json`)"},
	{"/.ssh/id_", "command accesses private SSH keys"},
	{"id_rsa", "command accesses private SSH key (`id_rsa`)"},
	{"id_ed25519", "command accesses private SSH key (`id_ed25519`)"},
	{".aws/credentials", "command accesses AWS credentials"},
	{".kube/config", "command accesses Kubernetes credentials"},
	{".netrc", "command accesses `.netrc` credentials"},
	{".config/mote/credentials.json", "command accesses stored Mote credentials"},
}

// classifyCredentialCommand detects shell commands that touch credential stores.
// These run as sensitive operations and still require approval in yolo mode.
func classifyCredentialCommand(cmd string) (string, bool) {
	norm := normalizeCommandForCheck(cmd)
	for _, entry := range credentialCommandPatterns {
		if strings.Contains(norm, entry.pattern) {
			return entry.reason, true
		}
	}
	return "", false
}

// sensitivePathReason classifies credential files, SSH keys, dotenv secrets,
// agent configuration stores, and Git metadata. Writes to these paths require
// approval in every mode, including yolo.
func sensitivePathReason(abs string) (string, bool) {
	base := strings.ToLower(filepath.Base(abs))
	slash := strings.ToLower(filepath.ToSlash(abs))
	if dir := config.ConfigDir(); dir != "" {
		if absDir, err := filepath.Abs(dir); err == nil {
			dir = resolveCanonicalPath("", absDir)
		}
		if isPathWithinDir(dir, abs) {
			if slices.Contains([]string{
				"auth.json", "mcp-auth.json", "trust.json", "settings.json",
				"mcp.json", "models.json", "credentials.json",
			}, base) ||
				isPathWithinDir(filepath.Join(dir, "mcp-credentials"), abs) ||
				isPathWithinDir(filepath.Join(dir, "mcp-oauth"), abs) {
				return "modifies protected agent credential or configuration store (" + base + ")", true
			}
		}
	}
	if strings.Contains(slash, "/.ssh/") || slices.Contains([]string{"id_rsa", "id_ed25519", "authorized_keys"}, base) {
		return "touches SSH key or configuration (" + base + ")", true
	}
	if strings.Contains(slash, "/.aws/credentials") || strings.Contains(slash, "/.kube/config") ||
		strings.Contains(slash, "/.gnupg/") || base == ".netrc" {
		return "touches cloud or credential configuration (" + base + ")", true
	}
	if base == ".env" || strings.HasPrefix(base, ".env.") {
		if !strings.HasSuffix(base, ".example") && !strings.HasSuffix(base, ".sample") && !strings.HasSuffix(base, ".template") {
			return "touches environment secret file (" + base + ")", true
		}
	}
	if slices.Contains(strings.Split(strings.TrimPrefix(slash, "/"), "/"), ".git") ||
		strings.Contains(slash, "/.git/hooks/") || strings.HasSuffix(slash, "/.git/config") {
		return "modifies protected Git metadata", true
	}
	return "", false
}

func isPathWithinDir(baseDir, candidate string) bool {
	if baseDir == "" || candidate == "" {
		return false
	}
	b := filepath.Clean(baseDir)
	c := filepath.Clean(candidate)
	if runtime.GOOS == "windows" {
		b = strings.ToLower(b)
		c = strings.ToLower(c)
	}
	rel, err := filepath.Rel(b, c)
	if err != nil {
		return false
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)))
}

func systemTempRoots() []string {
	var roots []string
	if tmp := os.TempDir(); tmp != "" {
		if info, err := os.Stat(tmp); err == nil && info.IsDir() {
			roots = append(roots, resolveCanonicalPath("", tmp))
		}
	}
	if runtime.GOOS != "windows" {
		for _, dir := range []string{"/tmp", "/var/tmp"} {
			if info, err := os.Stat(dir); err == nil && info.IsDir() {
				root := resolveCanonicalPath("", dir)
				if !slices.Contains(roots, root) {
					roots = append(roots, root)
				}
			}
		}
	}
	return roots
}

func isNewSystemTempFile(workspace, target string) bool {
	canon := resolveCanonicalPath(workspace, target)
	if _, err := os.Lstat(canon); err == nil {
		return false
	}
	for _, root := range systemTempRoots() {
		if canon != root && isPathWithinDir(root, canon) {
			return true
		}
	}
	return false
}
