package handler

import (
	"net/http"
	"os"
	"strings"

	"github.com/Tencent/WeKnora/internal/sandbox"
	"github.com/gin-gonic/gin"
)

const (
	// EditionCropCanon identifies the CropCanon agronomy distribution mode.
	EditionCropCanon = "cropcanon"
	// CropCanonDisabledReason marks enterprise capabilities gated off in CropCanon edition.
	CropCanonDisabledReason = "not_supported_in_cropcanon"
)

// ResolveEdition resolves the effective deployment edition with precedence:
// CROPCANON_EDITION env > WEKNORA_EDITION env > optional config edition > compile-time Edition.
func ResolveEdition(configEdition ...string) string {
	for _, envKey := range []string{"CROPCANON_EDITION", "WEKNORA_EDITION"} {
		if v := strings.TrimSpace(os.Getenv(envKey)); v != "" {
			return normalizeEditionName(v)
		}
	}
	for _, candidate := range configEdition {
		if v := strings.TrimSpace(candidate); v != "" {
			return normalizeEditionName(v)
		}
	}
	if v := strings.TrimSpace(Edition); v != "" {
		return normalizeEditionName(v)
	}
	return "standard"
}

func normalizeEditionName(edition string) string {
	trimmed := strings.TrimSpace(edition)
	if strings.EqualFold(trimmed, EditionCropCanon) {
		return EditionCropCanon
	}
	return trimmed
}

// DeploymentCapabilityKeys is the canonical capability key list shared with
// frontend/src/config/deploymentCapabilities.ts — keep both in sync.
var DeploymentCapabilityKeys = []string{
	"organizations",
	"agents",
	"integrations.im",
	"integrations.embed",
	"integrations.api",
	"integrations.mcpserver",
	"settings.mcp",
	"settings.websearch",
	"settings.vectorstore",
	"settings.storage",
	"settings.sandbox",
	"settings.sandbox.docker",
	"settings.sandbox.host",
	"settings.sandbox.remote",
	"settings.sandbox.user_allocation",
}

// DeploymentCapability describes whether a deployment exposes a feature route.
type DeploymentCapability struct {
	Supported bool   `json:"supported"`
	Reason    string `json:"reason,omitempty"`
}

// DeploymentCapabilitiesData is returned by GET /system/capabilities.
type DeploymentCapabilitiesData struct {
	Edition      string                          `json:"edition"`
	Capabilities map[string]DeploymentCapability `json:"capabilities"`
}

// DeploymentFeatureAvailability mirrors injected backend handlers/services.
type DeploymentFeatureAvailability struct {
	Organizations         bool
	Agents                bool
	IM                    bool
	Embed                 bool
	API                   bool
	MCPServer             bool
	MCP                   bool
	WebSearch             bool
	VectorStore           bool
	Storage               bool
	Sandbox               bool
	SandboxDocker         bool
	SandboxHost           bool
	SandboxRemote         bool
	SandboxUserAllocation bool
}

func supportedDeploymentCapability(supported bool) DeploymentCapability {
	if supported {
		return DeploymentCapability{Supported: true}
	}
	return DeploymentCapability{Supported: false, Reason: "route_not_registered"}
}

// BuildDeploymentCapabilities derives the deployment capability snapshot.
func BuildDeploymentCapabilities(
	edition string,
	available DeploymentFeatureAvailability,
) DeploymentCapabilitiesData {
	trimmedEdition := strings.TrimSpace(edition)
	isLite := strings.EqualFold(trimmedEdition, "lite")
	isCropCanon := strings.EqualFold(trimmedEdition, EditionCropCanon)
	if isCropCanon {
		edition = EditionCropCanon
	}

	organizations := supportedDeploymentCapability(available.Organizations && !isLite && !isCropCanon)
	if isCropCanon {
		organizations = DeploymentCapability{Supported: false, Reason: CropCanonDisabledReason}
	} else if isLite {
		organizations.Reason = "not_supported_in_lite"
	}

	imCap := supportedDeploymentCapability(available.IM)
	embedCap := supportedDeploymentCapability(available.Embed)
	sandboxCap := supportedDeploymentCapability(available.Sandbox)

	sandboxDocker := DeploymentCapability{
		Supported: available.Sandbox && available.SandboxDocker,
	}
	if available.Sandbox && !available.SandboxDocker {
		sandboxDocker.Reason = "docker_backend_disabled"
	} else if !available.Sandbox {
		sandboxDocker.Reason = "route_not_registered"
	}

	sandboxHost := DeploymentCapability{
		Supported: available.Sandbox && available.SandboxHost,
	}
	if available.Sandbox && !available.SandboxHost {
		// The platform has no OS-enforced backend (Windows/Linux today).
		sandboxHost.Reason = "platform_unsupported"
	} else if !available.Sandbox {
		sandboxHost.Reason = "route_not_registered"
	}

	sandboxRemote := DeploymentCapability{Supported: available.Sandbox && available.SandboxRemote}
	if available.Sandbox && !available.SandboxRemote {
		sandboxRemote.Reason = "not_supported_in_lite"
	} else if !available.Sandbox {
		sandboxRemote.Reason = "route_not_registered"
	}

	sandboxUserAllocation := DeploymentCapability{
		Supported: sandboxRemote.Supported && available.SandboxUserAllocation,
	}
	if !sandboxUserAllocation.Supported {
		sandboxUserAllocation.Reason = "deployment_gate_off"
		if !sandboxRemote.Supported {
			sandboxUserAllocation.Reason = sandboxRemote.Reason
		}
	}

	if isCropCanon {
		disabled := DeploymentCapability{Supported: false, Reason: CropCanonDisabledReason}
		imCap = disabled
		embedCap = disabled
		sandboxCap = disabled
		sandboxDocker = disabled
		sandboxHost = disabled
		sandboxRemote = disabled
		sandboxUserAllocation = disabled
	}

	return DeploymentCapabilitiesData{
		Edition: edition,
		Capabilities: map[string]DeploymentCapability{
			"organizations":                    organizations,
			"agents":                           supportedDeploymentCapability(available.Agents),
			"integrations.im":                  imCap,
			"integrations.embed":               embedCap,
			"integrations.api":                 supportedDeploymentCapability(available.API),
			"integrations.mcpserver":           supportedDeploymentCapability(available.MCPServer),
			"settings.mcp":                     supportedDeploymentCapability(available.MCP),
			"settings.websearch":               supportedDeploymentCapability(available.WebSearch),
			"settings.vectorstore":             supportedDeploymentCapability(available.VectorStore),
			"settings.storage":                 supportedDeploymentCapability(available.Storage),
			"settings.sandbox":                 sandboxCap,
			"settings.sandbox.docker":          sandboxDocker,
			"settings.sandbox.host":            sandboxHost,
			"settings.sandbox.remote":          sandboxRemote,
			"settings.sandbox.user_allocation": sandboxUserAllocation,
		},
	}
}

// BindDeploymentCapabilities stores the startup snapshot used by GetDeploymentCapabilities.
func (h *SystemHandler) BindDeploymentCapabilities(data DeploymentCapabilitiesData) {
	h.deploymentCapabilities = data
}

// GetDeploymentCapabilities godoc
// @Summary      获取部署能力清单
// @Description  返回当前部署版本及实际注册的后端路由所对应的功能能力；仅 supported=false 表示入口应隐藏
// @Tags         系统
// @Produce      json
// @Success 200 {object} handler.GetDeploymentCapabilitiesResponse
// @Router       /system/capabilities [get]
func (h *SystemHandler) GetDeploymentCapabilities(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{
		"code": 0,
		"msg":  "success",
		"data": overlayLiveDockerSandboxCapability(h.deploymentCapabilities),
	})
}

// overlayLiveDockerSandboxCapability replaces the startup snapshot's Docker
// flag with the live 3-tier value so a System Settings toggle is visible
// without restarting the process.
func overlayLiveDockerSandboxCapability(data DeploymentCapabilitiesData) DeploymentCapabilitiesData {
	caps := make(map[string]DeploymentCapability, len(data.Capabilities))
	for key, capability := range data.Capabilities {
		caps[key] = capability
	}
	if strings.EqualFold(strings.TrimSpace(data.Edition), EditionCropCanon) {
		data.Edition = EditionCropCanon
		disabled := DeploymentCapability{Supported: false, Reason: CropCanonDisabledReason}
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
			caps[key] = disabled
		}
		data.Capabilities = caps
		return data
	}
	sandboxCap := caps["settings.sandbox"]
	docker := DeploymentCapability{
		Supported: sandboxCap.Supported && sandbox.DockerBackendEnabled(),
	}
	if sandboxCap.Supported && !docker.Supported {
		docker.Reason = "docker_backend_disabled"
	} else if !sandboxCap.Supported {
		docker.Reason = "route_not_registered"
	}
	caps["settings.sandbox.docker"] = docker
	data.Capabilities = caps
	return data
}
