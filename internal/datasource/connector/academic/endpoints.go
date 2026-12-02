package academic

import (
	"fmt"
	"net/url"
	"strings"

	"github.com/Tencent/WeKnora/internal/datasource"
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
