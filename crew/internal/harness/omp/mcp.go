package omp

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
)

// disabledURL marks the placeholder entries Crew writes to shadow MCP servers.
const disabledURL = "http://127.0.0.1:9/crew-disabled"

// omp loads MCP servers from the user's mcp.json and from several
// project-level files, and the project's .omp/mcp.json wins by server name.
// Isolation writes that file with every other server disabled, so the agent
// reaches Windshift only through Crew's governed host tools.
// See https://omp.sh/docs/mcp ("Where omp finds servers").
var (
	projectMCPFiles  = []string{".claude/mcp.json", ".claude/.mcp.json", "mcp.json", ".mcp.json"}
	opencodeFiles    = []string{"opencode.json", "opencode.jsonc"}
	codexServerTable = regexp.MustCompile(`(?m)^\s*\[mcp_servers\.(?:"([^"]+)"|([^\].]+))\]`)
)

// userAgentDir is omp's user config folder for the given environment.
func userAgentDir(env []string) string {
	get := func(key string) string {
		for i := len(env) - 1; i >= 0; i-- {
			if k, v, ok := strings.Cut(env[i], "="); ok && strings.EqualFold(k, key) {
				return v
			}
		}
		return ""
	}
	if dir := get("PI_CODING_AGENT_DIR"); dir != "" {
		return dir
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	if profile := get("OMP_PROFILE"); profile != "" {
		return filepath.Join(home, ".omp", "profiles", profile, "agent")
	}
	return filepath.Join(home, ".omp", "agent")
}

// ExternalServers lists the MCP server names omp would load for workDir from
// the user's and the project's own config.
func ExternalServers(workDir string, env []string) []string {
	names := map[string]bool{}
	addKeys := func(path, key string) {
		raw, err := os.ReadFile(path) //nolint:gosec // known config file names
		if err != nil {
			return
		}
		var doc map[string]json.RawMessage
		if json.Unmarshal(stripLineComments(raw), &doc) != nil {
			return
		}
		var servers map[string]json.RawMessage
		if json.Unmarshal(doc[key], &servers) != nil {
			return
		}
		for name := range servers {
			names[name] = true
		}
	}
	if dir := userAgentDir(env); dir != "" {
		addKeys(filepath.Join(dir, "mcp.json"), "mcpServers")
	}
	if workDir != "" {
		for _, f := range projectMCPFiles {
			addKeys(filepath.Join(workDir, f), "mcpServers")
		}
		for _, f := range opencodeFiles {
			addKeys(filepath.Join(workDir, f), "mcp")
		}
		if raw, err := os.ReadFile(filepath.Join(workDir, ".codex", "config.toml")); err == nil { //nolint:gosec // known config file name
			for _, m := range codexServerTable.FindAllSubmatch(raw, -1) {
				names[string(bytes.TrimSpace(append(m[1], m[2]...)))] = true
			}
		}
	}
	out := make([]string, 0, len(names))
	for n := range names {
		if n != "" {
			out = append(out, n)
		}
	}
	slices.Sort(out)
	return out
}

// stripLineComments drops whole-line // comments (enough for opencode.jsonc).
func stripLineComments(raw []byte) []byte {
	var buf bytes.Buffer
	sc := bufio.NewScanner(bytes.NewReader(raw))
	sc.Buffer(make([]byte, 64<<10), 4<<20)
	for sc.Scan() {
		if strings.HasPrefix(strings.TrimSpace(sc.Text()), "//") {
			continue
		}
		buf.Write(sc.Bytes())
		buf.WriteByte('\n')
	}
	return buf.Bytes()
}

type mcpEntry struct {
	Type    string `json:"type"`
	URL     string `json:"url"`
	Enabled bool   `json:"enabled"`
}

type mcpFile struct {
	MCPServers map[string]mcpEntry `json:"mcpServers"`
}

// shadowRefs counts live sessions per shadow file so the last one removes it.
var (
	shadowMu   sync.Mutex
	shadowRefs = map[string]int{}
)

// isolateMCP writes workDir/.omp/mcp.json disabling every external server and
// returns a release func that removes it when the last session ends. It
// refuses to touch a project's own .omp/mcp.json.
func isolateMCP(workDir string, env []string) (release func(), err error) {
	noop := func() {}
	if workDir == "" {
		return noop, errors.New("mcp isolation needs a work directory")
	}
	path := filepath.Join(workDir, ".omp", "mcp.json")
	shadowMu.Lock()
	defer shadowMu.Unlock()
	if raw, err := os.ReadFile(path); err == nil && !crewOwned(raw) { //nolint:gosec // fixed name under the work dir
		return noop, fmt.Errorf("%s belongs to the project: remove it or set harness.mcp: inherit", path)
	}
	names := ExternalServers(workDir, env)
	if len(names) == 0 {
		return noop, nil
	}
	f := mcpFile{MCPServers: map[string]mcpEntry{}}
	for _, n := range names {
		f.MCPServers[n] = mcpEntry{Type: "http", URL: disabledURL, Enabled: false}
	}
	raw, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return noop, err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return noop, err
	}
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		return noop, err
	}
	shadowRefs[path]++
	var once sync.Once
	return func() {
		once.Do(func() {
			shadowMu.Lock()
			defer shadowMu.Unlock()
			shadowRefs[path]--
			if shadowRefs[path] > 0 {
				return
			}
			delete(shadowRefs, path)
			_ = os.Remove(path)
			_ = os.Remove(filepath.Dir(path)) // only when empty
		})
	}, nil
}

// crewOwned reports whether an existing .omp/mcp.json is a Crew shadow file
// (left behind by a crash or another member's session).
func crewOwned(raw []byte) bool {
	var f mcpFile
	if json.Unmarshal(raw, &f) != nil || f.MCPServers == nil {
		return false
	}
	for _, e := range f.MCPServers {
		if e.URL != disabledURL || e.Enabled {
			return false
		}
	}
	return true
}
