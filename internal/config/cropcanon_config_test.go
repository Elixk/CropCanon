package config

import (
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"testing"

	modelruntime "github.com/Tencent/WeKnora/internal/models/runtime"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

func repoRootFromTest(t *testing.T) string {
	t.Helper()
	_, thisFile, _, ok := runtime.Caller(0)
	require.True(t, ok)
	return filepath.Clean(filepath.Join(filepath.Dir(thisFile), "..", ".."))
}

func TestCropCanonConfigLoadsAndInitializesAgents(t *testing.T) {
	t.Setenv("CROPCANON_EDITION", "")
	t.Setenv("WEKNORA_EDITION", "")

	root := repoRootFromTest(t)
	cfgPath := filepath.Join(root, "config", "cropcanon.yaml")

	rawBytes, err := os.ReadFile(cfgPath)
	require.NoError(t, err)
	rawText := string(rawBytes)
	// Ensure zero hardcoded API keys or RFC1918 private server IPs in config/cropcanon.yaml.
	require.NotRegexp(t, regexp.MustCompile(`sk-[A-Za-z0-9]{16,}`), rawText)
	require.NotRegexp(t, regexp.MustCompile(`\b172\.21\.\d+\.\d+\b`), rawText)

	cfg, err := LoadConfigFile(cfgPath)
	require.NoError(t, err)
	require.Equal(t, "cropcanon", cfg.Edition)
	require.NotNil(t, cfg.Server)
	require.Equal(t, 8080, cfg.Server.Port)
	require.NotNil(t, cfg.Conversation)
	require.True(t, cfg.Conversation.EnableRerank)
	require.True(t, cfg.Conversation.EnableQueryExpansion)
	require.NotNil(t, cfg.KnowledgeBase)
	require.Equal(t, 512, cfg.KnowledgeBase.ChunkSize)
	require.NotNil(t, cfg.PromptTemplates)

	// Verify model gateway templates reference native CropCanon providers.
	providersSeen := map[string]bool{}
	for _, m := range cfg.Models {
		require.NotEmpty(t, m.ModelName)
		provider, _ := m.Parameters["provider"].(string)
		providersSeen[provider] = true
		apiKey, _ := m.Parameters["api_key"].(string)
		require.Empty(t, apiKey, "model %s must not embed plaintext API key", m.ModelName)
	}
	require.True(t, providersSeen["opencode_go"], "cropcanon.yaml must include opencode_go model template")
	require.True(t, providersSeen["local_crop_inference"], "cropcanon.yaml must include local_crop_inference model template")
	entries, err := cfg.CropCanonBuiltinModels()
	require.NoError(t, err)
	require.Len(t, entries, 3)
	require.Equal(t, cfg.Models[0].ModelName, entries[0].Name)
	require.Equal(t, "opencode_go", entries[0].Parameters.Provider)
	require.NotContains(t, entries[0].Parameters.BaseURL, "${")
	require.NotEmpty(t, entries[0].Parameters.ExtraConfig["user_agent"])
	for _, entry := range entries {
		require.NoError(t, modelruntime.ValidateRow(entry.Name, entry.Type, &entry.Parameters))
		resolved, err := modelruntime.Resolve(modelruntime.Ref{Provider: entry.Parameters.Provider, Model: entry.Name, ModelType: entry.Type, BaseURL: entry.Parameters.BaseURL, Extra: entry.Parameters.ExtraConfig})
		require.NoError(t, err)
		require.Equal(t, entry.Parameters.Provider, resolved.Vendor.ID, "gateway must not silently use the generic provider")
	}

	// Verify all 3 CropCanon agronomy built-in agents initialize cleanly after config load.
	agents := types.GetCropCanonBuiltinAgents(1)
	require.Len(t, agents, 3)
	for _, agent := range agents {
		require.NoError(t, agent.Validate(), "agent %s failed validation", agent.ID)
	}
}

func TestCropCanonComposeTopologyIsolation(t *testing.T) {
	root := repoRootFromTest(t)
	composePath := filepath.Join(root, "deploy", "docker-compose.cropcanon.yml")
	rawBytes, err := os.ReadFile(composePath)
	require.NoError(t, err)
	rawText := string(rawBytes)

	// Hygiene check: no private host IPs, SSH aliases, or hardcoded API keys.
	require.NotRegexp(t, regexp.MustCompile(`sk-[A-Za-z0-9]{16,}`), rawText)
	require.NotRegexp(t, regexp.MustCompile(`\b172\.21\.\d+\.\d+\b`), rawText)

	var doc struct {
		Name     string `yaml:"name"`
		Services map[string]struct {
			Platform    string   `yaml:"platform"`
			Image       string   `yaml:"image"`
			Ports       []string `yaml:"ports"`
			Environment []string `yaml:"environment"`
			Networks    []string `yaml:"networks"`
			Profiles    []string `yaml:"profiles"`
		} `yaml:"services"`
		Networks map[string]struct {
			Driver string `yaml:"driver"`
			IPAM   struct {
				Config []struct {
					Subnet string `yaml:"subnet"`
				} `yaml:"config"`
			} `yaml:"ipam"`
		} `yaml:"networks"`
	}
	require.NoError(t, yaml.Unmarshal(rawBytes, &doc))
	require.Equal(t, "cropcanon", doc.Name)

	// Required core services must exist and target linux/amd64.
	for _, svcName := range []string{"frontend", "app", "docreader", "postgres", "redis", "minio", "neo4j"} {
		svc, ok := doc.Services[svcName]
		require.True(t, ok, "missing core service %q", svcName)
		require.Equal(t, "linux/amd64", svc.Platform, "service %q must target linux/amd64", svcName)
		require.Contains(t, svc.Networks, "cropcanon-network")
	}

	// Optional external parser services must be gated by profiles.
	require.Contains(t, doc.Services["grobid"].Profiles, "grobid")
	require.Contains(t, doc.Services["mineru"].Profiles, "mineru")

	// App service must activate CropCanon edition and disable Docker sandbox.
	appEnv := strings.Join(doc.Services["app"].Environment, "\n")
	require.Contains(t, appEnv, "CROPCANON_EDITION=cropcanon")
	require.Contains(t, appEnv, "WEKNORA_EDITION=cropcanon")
	require.Contains(t, appEnv, "WEKNORA_SANDBOX_DOCKER_ENABLED=false")

	// Network must define a valid isolated CIDR subnet (default 172.30.0.0/24).
	netCfg, ok := doc.Networks["cropcanon-network"]
	require.True(t, ok, "missing cropcanon-network")
	require.Equal(t, "bridge", netCfg.Driver)
	require.NotEmpty(t, netCfg.IPAM.Config)
	subnetDefault := extractComposeDefault(netCfg.IPAM.Config[0].Subnet)
	prefix, err := netip.ParsePrefix(subnetDefault)
	require.NoError(t, err, "invalid subnet %q", subnetDefault)
	require.True(t, prefix.Addr().IsPrivate(), "subnet must be private RFC1918 CIDR")

	// Verify host ports have zero duplicates and zero overlap with default WeKnora or RAGFlow ports.
	forbiddenPorts := map[int]string{
		80:    "WeKnora/RAGFlow HTTP",
		443:   "RAGFlow HTTPS",
		3306:  "RAGFlow MySQL",
		5432:  "WeKnora Postgres",
		5455:  "RAGFlow Postgres",
		6379:  "WeKnora/RAGFlow Redis",
		7474:  "WeKnora Neo4j HTTP",
		7687:  "WeKnora Neo4j Bolt",
		8080:  "WeKnora App",
		8082:  "WeKnora MCP",
		9000:  "WeKnora/RAGFlow MinIO",
		9001:  "WeKnora/RAGFlow MinIO Console",
		9200:  "RAGFlow Elasticsearch",
		9380:  "RAGFlow API",
		50051: "WeKnora DocReader",
	}

	seenHostPorts := map[int]string{}
	for svcName, svc := range doc.Services {
		for _, mapping := range svc.Ports {
			// Expand each default before parsing; a loopback bind and a port
			// expression contain separate colons and must not be conflated.
			mapping = regexp.MustCompile(`\$\{[^{}]+:-([^{}]*)\}`).ReplaceAllString(mapping, "$1")
			idx := strings.LastIndex(mapping, ":")
			require.Greater(t, idx, 0, "port mapping %q on %s must be host:container", mapping, svcName)
			hostPart := mapping[:idx]
			host, portStr, err := net.SplitHostPort(hostPart)
			require.NoError(t, err, "port mapping must bind an explicit loopback host")
			require.True(t, net.ParseIP(host).IsLoopback(), "service %s must not expose its port on all interfaces", svcName)
			port, err := strconv.Atoi(portStr)
			require.NoError(t, err, "invalid host port %q on %s", hostPart, svcName)
			if conflict, bad := forbiddenPorts[port]; bad {
				t.Fatalf("service %s host port %d conflicts with %s", svcName, port, conflict)
			}
			if prev, dup := seenHostPorts[port]; dup {
				t.Fatalf("duplicate host port %d on %s and %s", port, prev, svcName)
			}
			seenHostPorts[port] = svcName
		}
	}
	require.NotEmpty(t, seenHostPorts)
}

func extractComposeDefault(expr string) string {
	expr = strings.TrimSpace(expr)
	if strings.HasPrefix(expr, "${") && strings.HasSuffix(expr, "}") {
		inner := expr[2 : len(expr)-1]
		if _, def, ok := strings.Cut(inner, ":-"); ok {
			return strings.TrimSpace(def)
		}
	}
	return expr
}
