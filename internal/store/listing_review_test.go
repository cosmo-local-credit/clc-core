package store

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestPoolListingPolicyAtSharedBoundary(t *testing.T) {
	id := int64(12)
	first := listingRegionMatch{ID: 1, Policy: ListingRequiresApproval, EditPolicy: ListingAutomatic, GrantID: &id}
	second := listingRegionMatch{ID: 2, Policy: ListingAutomatic, EditPolicy: ListingRequiresApproval}
	for _, test := range []struct {
		name, op, existing string
		matches            []listingRegionMatch
		policy             ListingPolicy
		trusted            int
		region             string
	}{
		{"new", "", "", []listingRegionMatch{first, second}, ListingAutomatic, 1, ""},
		{"edit", "edit", "", []listingRegionMatch{first, second}, ListingRequiresApproval, 0, "Shared border"},
		{"moving", "cross-region", "", []listingRegionMatch{first, second}, ListingRequiresApproval, 0, "Shared border"},
		{"pending", "edit", "7", nil, ListingRequiresApproval, 0, ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			preview, err := previewFromListingMatches(nil, nil, test.matches, test.op, test.existing)
			require.NoError(t, err)
			require.Equal(t, test.policy, preview.Policy)
			require.Len(t, preview.Trust, test.trusted)
			require.Equal(t, test.region, preview.RegionName)
			require.Nil(t, preview.RegionID)
		})
	}
}
