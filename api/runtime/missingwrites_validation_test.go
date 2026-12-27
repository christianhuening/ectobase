// Copyright ectobase contributors
// SPDX-License-Identifier: Apache-2.0

package runtime

import (
	"strings"
	"testing"

	"k8s.io/apimachinery/pkg/util/validation/field"
)

func TestMissingWrites(t *testing.T) {
	for name, tc := range map[string]struct {
		list []MissingWrites
		bad  string
	}{
		"nothing":               {},
		"two volumes":           {list: []MissingWrites{{VolumeUID: "a", Epoch: 1, Host: "h"}, {VolumeUID: "b", Epoch: 4}}},
		"no volume":             {list: []MissingWrites{{Epoch: 1}}, bad: "p[0].volumeUID"},
		"a volume twice":        {list: []MissingWrites{{VolumeUID: "a", Epoch: 1}, {VolumeUID: "a", Epoch: 2}}, bad: "p[1].volumeUID"},
		"no epoch":              {list: []MissingWrites{{VolumeUID: "a"}}, bad: "p[0].epoch"},
		"more than a host name": {list: []MissingWrites{{VolumeUID: "a", Epoch: 1, Host: strings.Repeat("h", 254)}}, bad: "p[0].host"},
	} {
		errs := validateMissingWrites(tc.list, field.NewPath("p"))
		if tc.bad == "" && len(errs) > 0 || tc.bad != "" && (len(errs) != 1 || errs[0].Field != tc.bad) {
			t.Errorf("%s: %v, want an error of %q", name, errs, tc.bad)
		}
	}
}
