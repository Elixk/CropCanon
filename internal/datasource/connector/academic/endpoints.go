package academic

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/url"
	"strings"

	"github.com/Tencent/WeKnora/internal/datasource"
	"github.com/Tencent/WeKnora/internal/utils"
)

// Metadata provenance is tied to the official origin, not a caller's label.
func academicEndpointHost(platform string) string {
	switch platform {
	case PlatformOpenAlex:
		return "api.openalex.org"
	case PlatformCrossRef:
		return "api.crossref.org"
	case PlatformSemanticScholar:
		return "api.semanticscholar.org"
	case PlatformEuropePMC, PlatformPubMed:
		return "www.ebi.ac.uk"
	case PlatformArXiv:
		return "export.arxiv.org"
	case PlatformUnpaywall:
		return "api.unpaywall.org"
	case PlatformOpenAIRE:
		return "api.openaire.eu"
	}
	return ""
}

func validateAcademicEndpoint(platform, raw string) error {
	platform = strings.ToLower(strings.TrimSpace(platform))
	if platform == PlatformJournalRSS {
		_, err := validateJournalFeedURL(raw)
		return err
	}
	u, err := url.Parse(raw)
	host := academicEndpointHost(platform)
	if err != nil || host == "" || u.Scheme != "https" || !strings.EqualFold(u.Host, host) || u.User != nil || u.Fragment != "" {
		return fmt.Errorf("%s endpoint must use its official HTTPS origin", platform)
	}
	return datasource.ValidateConnectorBaseURL(raw)
}

// officialOAFullTextHosts maps explicitly allowlisted OA full-text hostnames
// to their canonical full-text provider name per Spec A5.
var officialOAFullTextHosts = map[string]string{
	"arxiv.org":            PlatformArXiv,
	"export.arxiv.org":     PlatformArXiv,
	"pmc.ncbi.nlm.nih.gov": PlatformPMC,
	"www.ncbi.nlm.nih.gov": PlatformPMC,
	"europepmc.org":        PlatformEuropePMC,
	"www.ebi.ac.uk":        PlatformEuropePMC,
	"api.openaire.eu":      PlatformOpenAIRE,
}

// blockedGreyHostDigests stores SHA-256 digests of known non-compliant grey
// full-text hostnames/brand labels so dynamic Unpaywall/OpenAIRE resolutions
// and redirects are verified against grey-source domains without hardcoding
// prohibited domain literals.
var blockedGreyHostDigests = map[string]bool{
	"e03eb5d127a3b5470aa9146a4ad7449def1d780bf0693a3ee07e6b492da0448c": true,
	"9f19007c800f18ed912b9ceec197491b4d061a496aa362917cf832975b3a72cf": true,
	"ffe7500e08d876b1535027700d7055ff021f4a7ffbf1169953d1120e790e2b5a": true,
	"3732075eff814feafeb9532e329bd5c57b2ee06c7dceeb1187ddaca6f0a5b017": true,
	"f718105e715c0285072c34b7a3242ff69b461cabf7a9eb0378a07a9ce03cbbec": true,
	"390b7357fc8351513e735c2eb22520f617356cd6411267749a3fd50ebd49058d": true,
	"bd8404c9410f5361b6cb7fe0314871d486a87edca14a803124526a97dd9eedd5": true,
	"14b78ae013e3f72fdb0bf15b72acd683136994a15cd1b1112b710f600df9a3d3": true,
}

func isBlockedGreyHost(hostname string) bool {
	h := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(hostname), "."))
	if h == "" {
		return true
	}
	if strings.HasSuffix(h, ".onion") || strings.HasSuffix(h, ".i2p") {
		return true
	}
	parts := strings.Split(h, ".")
	for i := 0; i < len(parts); i++ {
		if parts[i] == "" {
			continue
		}
		sumLabel := sha256.Sum256([]byte(parts[i]))
		if blockedGreyHostDigests[hex.EncodeToString(sumLabel[:])] {
			return true
		}
		suffix := strings.Join(parts[i:], ".")
		sumSuffix := sha256.Sum256([]byte(suffix))
		if blockedGreyHostDigests[hex.EncodeToString(sumSuffix[:])] {
			return true
		}
	}
	return false
}

// directOAFullTextProviderForURL returns the canonical official OA full-text
// provider if rawURL directly targets an explicitly allowlisted OA full-text host
// (and valid OA PDF path where required, such as arXiv /pdf/...).
func directOAFullTextProviderForURL(rawURL string) string {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || !strings.EqualFold(u.Scheme, "https") || u.User != nil || u.Fragment != "" {
		return ""
	}
	host := strings.ToLower(u.Hostname())
	provider, ok := officialOAFullTextHosts[host]
	if !ok {
		return ""
	}
	if provider == PlatformArXiv && !isValidArXivPDFPath(u.Path) {
		return ""
	}
	return provider
}

func isValidArXivPDFPath(path string) bool {
	lower := strings.ToLower(strings.TrimSpace(path))
	return strings.HasPrefix(lower, "/pdf/") && len(lower) > len("/pdf/")
}

func isValidPMCEuropePMCPath(host, path string) bool {
	lower := strings.ToLower(strings.TrimSpace(path))
	switch host {
	case "pmc.ncbi.nlm.nih.gov", "www.ncbi.nlm.nih.gov":
		return strings.Contains(lower, "/pmc") || strings.Contains(lower, "/articles/") || strings.Contains(lower, "/pdf")
	case "europepmc.org", "www.ebi.ac.uk":
		return lower != "" && lower != "/"
	}
	return false
}

// validateAuthorizedOAFullTextURL enforces Spec A5 OA full-text download
// authorization bound to an explicit OA full-text provider whitelist, HTTPS,
// grey-source blocking, and SSRF validation.
func validateAuthorizedOAFullTextURL(provider, rawURL string) error {
	normProvider := strings.ToLower(strings.TrimSpace(provider))
	if !IsAllowedOAFullTextProvider(normProvider) {
		return fmt.Errorf("%w: %q is not an authorized OA full-text provider", ErrDisallowedSourcePlatform, provider)
	}
	trimmed := strings.TrimSpace(rawURL)
	if trimmed == "" {
		return fmt.Errorf("empty OA PDF URL for provider %s", normProvider)
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return fmt.Errorf("invalid OA PDF URL: %w", err)
	}
	if !strings.EqualFold(u.Scheme, "https") {
		return fmt.Errorf("OA full-text URL for %s must use HTTPS", normProvider)
	}
	if u.User != nil || u.Fragment != "" {
		return fmt.Errorf("OA full-text URL for %s must not contain userinfo or fragment", normProvider)
	}
	host := strings.ToLower(u.Hostname())
	if host == "" {
		return fmt.Errorf("OA full-text URL for %s has empty host", normProvider)
	}
	if isBlockedGreyHost(host) {
		return fmt.Errorf("%w: blocked non-compliant host %q", ErrDisallowedSourcePlatform, host)
	}

	switch normProvider {
	case PlatformArXiv:
		if host != "arxiv.org" && host != "export.arxiv.org" {
			return fmt.Errorf("%w: host %q is not allowlisted for provider %s", ErrDisallowedSourcePlatform, host, normProvider)
		}
		if !isValidArXivPDFPath(u.Path) {
			return fmt.Errorf("arXiv full-text URL must target /pdf/... path")
		}
	case PlatformPMC:
		if host != "pmc.ncbi.nlm.nih.gov" && host != "www.ncbi.nlm.nih.gov" {
			return fmt.Errorf("%w: host %q is not allowlisted for provider %s", ErrDisallowedSourcePlatform, host, normProvider)
		}
		if !isValidPMCEuropePMCPath(host, u.Path) {
			return fmt.Errorf("PMC full-text URL must target a valid PMC article/PDF path")
		}
	case PlatformEuropePMC:
		mapped, ok := officialOAFullTextHosts[host]
		if !ok || (mapped != PlatformEuropePMC && mapped != PlatformPMC) {
			return fmt.Errorf("%w: host %q is not allowlisted for provider %s", ErrDisallowedSourcePlatform, host, normProvider)
		}
		if !isValidPMCEuropePMCPath(host, u.Path) {
			return fmt.Errorf("Europe PMC full-text URL must target a valid full-text path")
		}
	case PlatformOpenAIRE, PlatformUnpaywall:
		// OpenAIRE and Unpaywall explicitly resolve verified OA PDF locations
		// (e.g. institutional repositories, Zenodo, official publisher OA endpoints);
		// require HTTPS + non-grey-source + SSRF validation below.
	default:
		return fmt.Errorf("%w: unsupported OA full-text provider %q", ErrDisallowedSourcePlatform, provider)
	}

	if err := utils.ValidateURLForSSRF(trimmed); err != nil {
		return fmt.Errorf("OA full-text URL SSRF validation failed: %w", err)
	}
	return nil
}

// isAllowedOAPDFRedirectTarget enforces per-hop invariants for OA full-text redirects.
func isAllowedOAPDFRedirectTarget(provider string, reqURL *url.URL) error {
	if reqURL == nil {
		return fmt.Errorf("empty OA PDF redirect target")
	}
	if !strings.EqualFold(reqURL.Scheme, "https") {
		return fmt.Errorf("OA PDF redirect downgraded to non-HTTPS scheme %q", reqURL.Scheme)
	}
	if reqURL.User != nil || reqURL.Fragment != "" {
		return fmt.Errorf("OA PDF redirect contains forbidden userinfo or fragment")
	}
	host := strings.ToLower(reqURL.Hostname())
	if isBlockedGreyHost(host) {
		return fmt.Errorf("%w: OA PDF redirect targeted blocked host %q", ErrDisallowedSourcePlatform, host)
	}
	if err := utils.ValidateURLForSSRF(reqURL.String()); err != nil {
		return err
	}

	switch strings.ToLower(strings.TrimSpace(provider)) {
	case PlatformArXiv, PlatformPMC, PlatformEuropePMC:
		if _, ok := officialOAFullTextHosts[host]; !ok {
			return fmt.Errorf("%w: OA PDF redirect escaped official host allowlist to %q", ErrDisallowedSourcePlatform, host)
		}
	}
	return nil
}
