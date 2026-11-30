package router

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Tencent/WeKnora/internal/application/service"
	"github.com/Tencent/WeKnora/internal/config"
	"github.com/Tencent/WeKnora/internal/handler"
	"github.com/Tencent/WeKnora/internal/sandbox"
	"github.com/gin-gonic/gin"
)

func allDeploymentFeaturesAvailable() handler.DeploymentFeatureAvailability {
	return handler.DeploymentFeatureAvailability{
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
	}
}

func TestBuildDeploymentCapabilitiesHidesOrganizationsInLite(t *testing.T) {
	result := handler.BuildDeploymentCapabilities("lite", allDeploymentFeaturesAvailable())

	organization := result.Capabilities["organizations"]
	if organization.Supported {
		t.Fatal("organizations should be unsupported in lite edition")
	}
	if organization.Reason != "not_supported_in_lite" {
		t.Fatalf("organization reason = %q, want not_supported_in_lite", organization.Reason)
	}
	if !result.Capabilities["agents"].Supported {
		t.Fatal("agents should remain supported in lite edition")
	}
}

func TestBuildDeploymentCapabilitiesHidesDockerUnlessOptedIn(t *testing.T) {
	result := handler.BuildDeploymentCapabilities("standard", allDeploymentFeaturesAvailable())
	docker := result.Capabilities["settings.sandbox.docker"]
	if docker.Supported {
		t.Fatal("docker sandbox must stay disabled until the deployment opts in")
	}
	if docker.Reason != "docker_backend_disabled" {
		t.Fatalf("docker reason = %q, want docker_backend_disabled", docker.Reason)
	}

	available := allDeploymentFeaturesAvailable()
	available.SandboxDocker = true
	enabled := handler.BuildDeploymentCapabilities("standard", available)
	if !enabled.Capabilities["settings.sandbox.docker"].Supported {
		t.Fatal("SandboxDocker true must expose the docker backend")
	}
}

func TestBuildDeploymentCapabilitiesReflectsMissingRoutes(t *testing.T) {
	available := allDeploymentFeaturesAvailable()
	available.Embed = false
	available.MCP = false

	result := handler.BuildDeploymentCapabilities("standard", available)

	for _, key := range []string{"integrations.embed", "settings.mcp"} {
		capability := result.Capabilities[key]
		if capability.Supported {
			t.Fatalf("%s should be unsupported", key)
		}
		if capability.Reason != "route_not_registered" {
			t.Fatalf("%s reason = %q, want route_not_registered", key, capability.Reason)
		}
	}
	if !result.Capabilities["settings.storage"].Supported {
		t.Fatal("an available route should remain supported")
	}
}

func TestDeploymentCapabilitiesExposeHostWhenManagerPresent(t *testing.T) {
	params := RouterParams{SandboxConfigHandler: &handler.SandboxConfigHandler{}}
	hostOff := deploymentCapabilitiesFromRouter(params).Capabilities["settings.sandbox.host"]
	if hostOff.Supported {
		t.Fatal("host capability must stay off when no host manager is provided")
	}

	params.HostSandbox = service.HostSandboxManager{Manager: stubHostCapabilityManager{}}
	hostOn := deploymentCapabilitiesFromRouter(params).Capabilities["settings.sandbox.host"]
	if !hostOn.Supported {
		t.Fatal("host capability must be on when the host manager is non-nil")
	}
}

type stubHostCapabilityManager struct{}

func (stubHostCapabilityManager) Execute(context.Context, *sandbox.ExecuteConfig) (*sandbox.ExecuteResult, error) {
	return nil, nil
}
func (stubHostCapabilityManager) Cleanup(context.Context) error { return nil }
func (stubHostCapabilityManager) GetSandbox() sandbox.Sandbox   { return nil }
func (stubHostCapabilityManager) GetType() sandbox.SandboxType  { return sandbox.SandboxTypeHost }

func TestGetDeploymentCapabilitiesHandlerReturnsSnapshot(t *testing.T) {
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	want := handler.BuildDeploymentCapabilities("standard", allDeploymentFeaturesAvailable())
	systemHandler := &handler.SystemHandler{}
	systemHandler.BindDeploymentCapabilities(want)
	engine.GET("/capabilities", systemHandler.GetDeploymentCapabilities)

	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, "/capabilities", nil)
	engine.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", recorder.Code, http.StatusOK)
	}
	var body struct {
		Code int                                `json:"code"`
		Data handler.DeploymentCapabilitiesData `json:"data"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if body.Code != 0 || body.Data.Edition != "standard" {
		t.Fatalf("response = %#v", body)
	}
	if !body.Data.Capabilities["integrations.embed"].Supported {
		t.Fatal("embed capability should be returned")
	}
}

func TestDeploymentCapabilitiesFromRouterCropCanon(t *testing.T) {
	t.Setenv("CROPCANON_EDITION", "")
	t.Setenv("WEKNORA_EDITION", "")

	params := RouterParams{
		Config:                      &config.Config{Edition: "cropcanon"},
		OrganizationHandler:         &handler.OrganizationHandler{},
		CustomAgentHandler:          &handler.CustomAgentHandler{},
		IMHandler:                   &handler.IMHandler{},
		EmbedChannelHandler:         &handler.EmbedChannelHandler{},
		MCPServiceHandler:           &handler.MCPServiceHandler{},
		MCPCredentialsHandler:       &handler.MCPCredentialsHandler{},
		MCPOAuthHandler:             &handler.MCPOAuthHandler{},
		SandboxConfigHandler:        &handler.SandboxConfigHandler{},
		HostSandbox:                 service.HostSandboxManager{Manager: stubHostCapabilityManager{}},
	}

	got := deploymentCapabilitiesFromRouter(params)
	if got.Edition != handler.EditionCropCanon {
		t.Fatalf("edition = %q, want %q", got.Edition, handler.EditionCropCanon)
	}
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
		if got.Capabilities[key].Supported {
			t.Fatalf("%s must be disabled in cropcanon edition", key)
		}
		if got.Capabilities[key].Reason != handler.CropCanonDisabledReason {
			t.Fatalf("%s reason = %q, want %q", key, got.Capabilities[key].Reason, handler.CropCanonDisabledReason)
		}
	}
	if !got.Capabilities["agents"].Supported || !got.Capabilities["settings.mcp"].Supported {
		t.Fatalf("agents and settings.mcp must remain enabled when wired: %#v", got.Capabilities)
	}

	// Verify HTTP /api/v1/system/capabilities returns 200 with CropCanon gated snapshot.
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	systemHandler := &handler.SystemHandler{}
	systemHandler.BindDeploymentCapabilities(got)
	engine.GET("/api/v1/system/capabilities", systemHandler.GetDeploymentCapabilities)

	recorder := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/system/capabilities", nil)
	engine.ServeHTTP(recorder, req)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", recorder.Code, http.StatusOK)
	}
	var body struct {
		Code int                                `json:"code"`
		Data handler.DeploymentCapabilitiesData `json:"data"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if body.Code != 0 || body.Data.Edition != handler.EditionCropCanon {
		t.Fatalf("unexpected response = %#v", body)
	}
	if body.Data.Capabilities["settings.sandbox.docker"].Reason != handler.CropCanonDisabledReason {
		t.Fatalf("docker reason = %q, want %q", body.Data.Capabilities["settings.sandbox.docker"].Reason, handler.CropCanonDisabledReason)
	}
}
