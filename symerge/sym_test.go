// DejaVu - Data snapshot and sync.
// Copyright (c) 2022-present, b3log.org
//
// This program is free software: you can redistribute it and/or modify
// it under the terms of the GNU Affero General Public License as published by
// the Free Software Foundation, either version 3 of the License, or
// (at your option) any later version.
//
// This program is distributed in the hope that it will be useful,
// but WITHOUT ANY WARRANTY; without even the implied warranty of
// MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE.  See the
// GNU Affero General Public License for more details.
//
// You should have received a copy of the GNU Affero General Public License
// along with this program.  If not, see <https://www.gnu.org/licenses/>.

package symerge

import (
	"bytes"
	"math/rand"
	"sort"
	"testing"
)

func sortedNames(m map[string][]byte) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// When no block was changed on both sides, the result must not depend on
// which side is called first: any device merging the same two versions
// gets the same bytes.
func TestSwapSides(t *testing.T) {
	same, diff, lossyN := 0, 0, 0
	for seed := int64(0); seed < 60; seed++ {
		rng := rand.New(rand.NewSource(seed))
		fx := fixtures(t)
		for _, name := range sortedNames(fx) {
			data := fx[name]
			x, _, _ := mutate(t, rng, data, "x")
			y, _, _ := mutate(t, rng, data, "y")
			m1, l1, ok1 := Merge(data, x, y)
			m2, _, ok2 := Merge(data, y, x)
			if !ok1 || !ok2 {
				continue
			}
			if l1 {
				lossyN++
				continue
			}
			if bytes.Equal(m1, m2) {
				same++
			} else {
				diff++
			}
		}
	}
	t.Logf("non-lossy: same=%d different=%d; lossy=%d", same, diff, lossyN)
	if diff > 0 {
		t.Fatalf("%d merges depend on which side is first", diff)
	}
}
