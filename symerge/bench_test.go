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
	"math/rand"
	"sort"
	"testing"
)

// BenchmarkMerge merges two independently edited versions of each guide
// document. One iteration is one pass over all of them.
func BenchmarkMerge(b *testing.B) {
	fx := fixtures(b)
	var names []string
	for n := range fx {
		names = append(names, n)
	}
	sort.Strings(names)
	type tc struct{ base, x, y []byte }
	var cases []tc
	total := 0
	rng := rand.New(rand.NewSource(1))
	for _, n := range names {
		x, _, _ := mutate(b, rng, fx[n], "x")
		y, _, _ := mutate(b, rng, fx[n], "y")
		cases = append(cases, tc{fx[n], x, y})
		total += len(fx[n])
	}
	b.SetBytes(int64(total))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		for _, c := range cases {
			if _, _, ok := Merge(c.base, c.x, c.y); !ok {
				b.Fatal("merge failed")
			}
		}
	}
	b.ReportMetric(float64(len(cases)), "docs/op")
}
