package academic

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestAcademicPublicURLsDoNotExposeContactOrCredentials(t *testing.T) {
	require.Equal(t, "https://api.unpaywall.org/v2/10.1234/cane", publicAcademicURL("https://user:secret@api.unpaywall.org/v2/10.1234/cane?email=private%40example.org#token"))
}

func TestIdentifierBridgeMergesEveryExistingComponent(t *testing.T) {
	records := []AcademicRecord{
		{Title: "Sugarcane", DOI: "10.1234/cane", Venue: "Field Crops", SourcePlatforms: []string{PlatformCrossRef}},
		{Title: "Sugarcane", ArXivID: "2401.12345", Abstract: "Original abstract", SourcePlatforms: []string{PlatformArXiv}},
		{Title: "Sugarcane", PMID: "1234", Year: 2024, SourcePlatforms: []string{PlatformPubMed}},
		{Title: "Sugarcane", DOI: "10.1234/cane", ArXivID: "2401.12345", PMID: "1234", SourcePlatforms: []string{PlatformOpenAlex}},
	}
	for _, order := range [][]int{{0, 1, 2, 3}, {3, 2, 1, 0}, {1, 0, 3, 2}} {
		var input []AcademicRecord
		for _, i := range order {
			input = append(input, records[i])
		}
		merged := DeduplicateAndMergeRecords(input)
		require.Len(t, merged, 1)
		require.Equal(t, "doi:10.1234/cane", merged[0].ExternalID)
		require.Equal(t, "Original abstract", merged[0].Abstract)
		require.Equal(t, "Field Crops", merged[0].Venue)
		require.Len(t, merged[0].SourcePlatforms, 4)
		require.Len(t, DeduplicateAndMergeRecords(merged), 1)
	}
}
