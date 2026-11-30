package handler

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/sandbox"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestDeploymentCapabilityKeysMatchFrontend(t *testing.T) {
	frontendKeys, err := readFrontendDeploymentCapabilityKeys()
	if err != nil {
		t.Fatalf("read frontend capability keys: %v", err)
	}

	if !slices.Equal(DeploymentCapabilityKeys, frontendKeys) {
		t.Fatalf("backend keys = %#v, frontend keys = %#v", DeploymentCapabilityKeys, frontendKeys)
	}
}

func TestBuildDeploymentCapabilitiesIncludesAllKeys(t *testing.T) {
	result := BuildDeploymentCapabilities("standard", DeploymentFeatureAvailability{
		Organizations: true,
		Agents:        true,
		IM:            true,
		Embed:         true,
		API:           true,
		MCP:           true,
		WebSearch:     true,
		VectorStore:   true,
		Storage:       true,
		Sandbox:       true,
	})

	for _, key := range DeploymentCapabilityKeys {
		if _, ok := result.Capabilities[key]; !ok {
			t.Fatalf("missing capability key %q", key)
		}
	}
}

func TestOverlayLiveDockerSandboxCapabilityIgnoresStartupSnapshot(t *testing.T) {
	sandbox.ClearDockerBackendEnabledOverride()
	t.Cleanup(sandbox.ClearDockerBackendEnabledOverride)
	t.Setenv(sandbox.DockerBackendEnabledEnv, "")

	snapshot := BuildDeploymentCapabilities("standard", DeploymentFeatureAvailability{
		Sandbox:       true,
		SandboxDocker: true,
	})
	live := overlayLiveDockerSandboxCapability(snapshot)
	docker := live.Capabilities["settings.sandbox.docker"]
	if docker.Supported {
		t.Fatal("live env off must hide docker even if the startup snapshot was on")
	}
	if docker.Reason != "docker_backend_disabled" {
		t.Fatalf("reason = %q, want docker_backend_disabled", docker.Reason)
	}

	t.Setenv(sandbox.DockerBackendEnabledEnv, "true")
	enabled := overlayLiveDockerSandboxCapability(snapshot)
	if !enabled.Capabilities["settings.sandbox.docker"].Supported {
		t.Fatal("live env true must expose docker")
	}
}

func readFrontendDeploymentCapabilityKeys() ([]string, error) {
	_, thisFile, _, ok := runtime.Caller(0)
	if !ok {
		return nil, os.ErrInvalid
	}
	repoRoot := filepath.Clean(filepath.Join(filepath.Dir(thisFile), "..", ".."))
	frontendPath := filepath.Join(repoRoot, "frontend", "src", "config", "deploymentCapabilities.ts")
	content, err := os.ReadFile(frontendPath)
	if err != nil {
		return nil, err
	}

	re := regexp.MustCompile(`(?s)export const DEPLOYMENT_CAPABILITY_KEYS = \[(.*?)\]`)
	match := re.FindSubmatch(content)
	if len(match) < 2 {
		return nil, os.ErrInvalid
	}

	var keys []string
	for _, line := range strings.Split(string(match[1]), "\n") {
		line = strings.TrimRight(strings.TrimSpace(line), ",")
		if line == "" {
			continue
		}
		line = strings.Trim(line, `'`)
		keys = append(keys, line)
	}
	return keys, nil
}

func TestHostSandboxCapabilityFollowsAvailability(t *testing.T) {
	data := BuildDeploymentCapabilities("lite", DeploymentFeatureAvailability{
		Sandbox:     true,
		SandboxHost: true,
	})
	require.True(t, data.Capabilities["settings.sandbox.host"].Supported)

	off := BuildDeploymentCapabilities("lite", DeploymentFeatureAvailability{
		Sandbox: true,
	})
	require.False(t, off.Capabilities["settings.sandbox.host"].Supported)
	require.Equal(t, "platform_unsupported",
		off.Capabilities["settings.sandbox.host"].Reason)
}

func TestRemoteSandboxCapabilityIsOffOnLiteDesktop(t *testing.T) {
	on := BuildDeploymentCapabilities("standard", DeploymentFeatureAvailability{Sandbox: true, SandboxRemote: true})
	require.True(t, on.Capabilities["settings.sandbox.remote"].Supported)

	off := BuildDeploymentCapabilities("lite", DeploymentFeatureAvailability{
		Sandbox: true, SandboxRemote: false, SandboxHost: true,
	})
	require.False(t, off.Capabilities["settings.sandbox.remote"].Supported)
	require.Equal(t, "not_supported_in_lite", off.Capabilities["settings.sandbox.remote"].Reason)

	none := BuildDeploymentCapabilities("standard", DeploymentFeatureAvailability{})
	require.Equal(t, "route_not_registered", none.Capabilities["settings.sandbox.remote"].Reason)
}

func TestBuildDeploymentCapabilitiesUserAllocation(t *testing.T) {
	off := BuildDeploymentCapabilities("standard", DeploymentFeatureAvailability{Sandbox: true, SandboxRemote: true})
	require.False(t, off.Capabilities["settings.sandbox.user_allocation"].Supported)
	require.Equal(t, "deployment_gate_off", off.Capabilities["settings.sandbox.user_allocation"].Reason)

	on := BuildDeploymentCapabilities("standard", DeploymentFeatureAvailability{
		Sandbox: true, SandboxRemote: true, SandboxUserAllocation: true,
	})
	require.True(t, on.Capabilities["settings.sandbox.user_allocation"].Supported)
}

func TestBuildDeploymentCapabilitiesCropCanon(t *testing.T) {
	allAvailable := DeploymentFeatureAvailability{
		Organizations:         true,
		Agents:                true,
		IM:                    true,
		Embed:                 true,
		API:                   true,
		MCPServer:             true,
		MCP:                   true,
		WebSearch:             true,
		VectorStore:           true,
		Storage:               true,
		Sandbox:               true,
		SandboxDocker:         true,
		SandboxHost:           true,
		SandboxRemote:         true,
		SandboxUserAllocation: true,
	}

	for _, rawEdition := range []string{"cropcanon", "CropCanon", " CROPCANON "} {
		t.Run(rawEdition, func(t *testing.T) {
			data := BuildDeploymentCapabilities(rawEdition, allAvailable)
			require.Equal(t, EditionCropCanon, data.Edition)
			for _, key := range DeploymentCapabilityKeys {
				_, ok := data.Capabilities[key]
				require.True(t, ok, "missing capability key %q", key)
			}

			disabledKeys := []string{
				"organizations",
				"integrations.im",
				"integrations.embed",
				"settings.sandbox",
				"settings.sandbox.docker",
				"settings.sandbox.host",
				"settings.sandbox.remote",
				"settings.sandbox.user_allocation",
			}
			for _, key := range disabledKeys {
				capVal := data.Capabilities[key]
				require.False(t, capVal.Supported, "expected %s disabled in cropcanon", key)
				require.Equal(t, CropCanonDisabledReason, capVal.Reason, "expected %s reason", key)
			}

			for _, key := range []string{"agents", "integrations.mcpserver", "settings.mcp"} {
				require.True(t, data.Capabilities[key].Supported, "expected %s enabled in cropcanon", key)
				require.Empty(t, data.Capabilities[key].Reason)
			}
		})
	}
}

func TestOverlayLiveDockerSandboxCapabilityRespectsCropCanon(t *testing.T) {
	sandbox.ClearDockerBackendEnabledOverride()
	t.Cleanup(sandbox.ClearDockerBackendEnabledOverride)
	t.Setenv(sandbox.DockerBackendEnabledEnv, "true")

	snapshot := BuildDeploymentCapabilities("cropcanon", DeploymentFeatureAvailability{
		Organizations:         true,
		Agents:                true,
		IM:                    true,
		Embed:                 true,
		MCPServer:             true,
		MCP:                   true,
		Sandbox:               true,
		SandboxDocker:         true,
		SandboxHost:           true,
		SandboxRemote:         true,
		SandboxUserAllocation: true,
	})
	live := overlayLiveDockerSandboxCapability(snapshot)
	require.Equal(t, EditionCropCanon, live.Edition)
	require.False(t, live.Capabilities["settings.sandbox"].Supported)
	require.Equal(t, CropCanonDisabledReason, live.Capabilities["settings.sandbox"].Reason)
	require.False(t, live.Capabilities["settings.sandbox.docker"].Supported)
	require.Equal(t, CropCanonDisabledReason, live.Capabilities["settings.sandbox.docker"].Reason)
	require.True(t, live.Capabilities["agents"].Supported)
	require.True(t, live.Capabilities["integrations.mcpserver"].Supported)
	require.True(t, live.Capabilities["settings.mcp"].Supported)
}

func TestGetDeploymentCapabilitiesHTTPCropCanon(t *testing.T) {
	gin.SetMode(gin.TestMode)
	sandbox.ClearDockerBackendEnabledOverride()
	t.Cleanup(sandbox.ClearDockerBackendEnabledOverride)
	t.Setenv(sandbox.DockerBackendEnabledEnv, "true")

	engine := gin.New()
	systemHandler := &SystemHandler{}
	systemHandler.BindDeploymentCapabilities(BuildDeploymentCapabilities("CropCanon", DeploymentFeatureAvailability{
		Organizations:         true,
		Agents:                true,
		IM:                    true,
		Embed:                 true,
		API:                   true,
		MCPServer:             true,
		MCP:                   true,
		WebSearch:             true,
		VectorStore:           true,
		Storage:               true,
		Sandbox:               true,
		SandboxDocker:         true,
		SandboxHost:           true,
		SandboxRemote:         true,
		SandboxUserAllocation: true,
	}))
	engine.GET("/api/v1/system/capabilities", systemHandler.GetDeploymentCapabilities)

	recorder := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/system/capabilities", nil)
	engine.ServeHTTP(recorder, req)

	require.Equal(t, http.StatusOK, recorder.Code)
	var body struct {
		Code int                        `json:"code"`
		Msg  string                     `json:"msg"`
		Data DeploymentCapabilitiesData `json:"data"`
	}
	require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &body))
	require.Equal(t, 0, body.Code)
	require.Equal(t, EditionCropCanon, body.Data.Edition)

	for _, key := range []string{
		"organizations",
		"integrations.im",
		"integrations.embed",
		"settings.sandbox",
		"settings.sandbox.docker",
		"settings.sandbox.host",
		"settings.sandbox.remote",
		"settings.sandbox.user_allocation",
	} {
		require.False(t, body.Data.Capabilities[key].Supported, "key %s should be unsupported", key)
		require.Equal(t, CropCanonDisabledReason, body.Data.Capabilities[key].Reason, "key %s reason", key)
	}
	for _, key := range []string{"agents", "integrations.mcpserver", "settings.mcp"} {
		require.True(t, body.Data.Capabilities[key].Supported, "key %s should remain supported", key)
	}
}

func TestResolveEditionPrecedence(t *testing.T) {
	prevEdition := Edition
	t.Cleanup(func() { Edition = prevEdition })
	Edition = "standard"

	t.Setenv("CROPCANON_EDITION", "")
	t.Setenv("WEKNORA_EDITION", "")
	require.Equal(t, "standard", ResolveEdition())
	require.Equal(t, EditionCropCanon, ResolveEdition("CropCanon"))

	t.Setenv("WEKNORA_EDITION", "cropcanon")
	require.Equal(t, EditionCropCanon, ResolveEdition("standard"))

	t.Setenv("CROPCANON_EDITION", "CropCanon")
	t.Setenv("WEKNORA_EDITION", "lite")
	require.Equal(t, EditionCropCanon, ResolveEdition("standard"))
}
