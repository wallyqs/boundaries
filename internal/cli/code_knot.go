//go:build darwin || linux

// Adapted from Sumi's Orbit demo, examples/go/orbit/scene.go (MIT).
// Copyright (c) 2026 Waldemar Quevedo
//
// Permission is hereby granted, free of charge, to any person obtaining a copy
// of this software and associated documentation files (the "Software"), to deal
// in the Software without restriction, including without limitation the rights
// to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
// copies of the Software, and to permit persons to whom the Software is
// furnished to do so, subject to the following conditions:
//
// The above copyright notice and this permission notice shall be included in all
// copies or substantial portions of the Software.
//
// THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
// IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
// FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
// AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
// LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
// OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE
// SOFTWARE.

package cli

import (
	"math"
	"strings"
	"sync"

	sumi "github.com/wallyqs/boundaries.dev/internal/sumi"
	"github.com/wallyqs/boundaries.dev/internal/sumi/ui"
)

type knotVec struct{ x, y, z float64 }

func (v knotVec) add(w knotVec) knotVec { return knotVec{v.x + w.x, v.y + w.y, v.z + w.z} }
func (v knotVec) mul(k float64) knotVec { return knotVec{v.x * k, v.y * k, v.z * k} }
func (v knotVec) cross(w knotVec) knotVec {
	return knotVec{v.y*w.z - v.z*w.y, v.z*w.x - v.x*w.z, v.x*w.y - v.y*w.x}
}
func (v knotVec) unit() knotVec { return v.mul(1 / math.Sqrt(v.x*v.x+v.y*v.y+v.z*v.z)) }

type knotSample struct{ point, normal knotVec }

// Sweep Orbit's circular tube along its (2,3) torus knot. The landing
// rectangle is capped at 68 × 32 cells, so a smaller mesh suffices.
var codeKnotMesh = sync.OnceValue(func() []knotSample {
	path := func(t float64) knotVec {
		r := .54 + .31*math.Cos(3*t)
		return knotVec{r * math.Cos(2*t), r * math.Sin(2*t), .31 * math.Sin(3*t)}
	}
	const rings, sides = 256, 32
	points := make([]knotSample, 0, rings*sides)
	for i := range rings {
		t := float64(i) * 2 * math.Pi / rings
		center := path(t)
		tangent := path(t + .001).add(path(t - .001).mul(-1)).unit()
		a := tangent.cross(knotVec{z: 1}).unit()
		b := tangent.cross(a)
		for j := range sides {
			s, c := math.Sincos(float64(j) * 2 * math.Pi / sides)
			n := a.mul(s).add(b.mul(c))
			points = append(points, knotSample{center.add(n.mul(.135)), n})
		}
	}
	return points
})

var codeKnotColors = sync.OnceValue(func() []string {
	stops := []sumi.TTEColor{{RgbColor: "5043ab"}, {RgbColor: "12c6cc"}, {RgbColor: "e2ffed"}}
	spectrum, err := sumi.TteGradientSpectrum(stops, int64(4), false)
	if err != nil {
		return []string{""}
	}
	colors := make([]string, len(spectrum))
	for i, c := range spectrum {
		colors[i] = sumi.TteColorToAnsiFg(c)
	}
	return colors
})

// Use the nearest surface in each terminal cell so the crossings change
// naturally in motion. Account for the roughly 1:2 cell aspect ratio.
func codeKnotView(width, height int, angle float64) *ui.Node {
	const ink = ".,:;!+*ox%#@"
	sx, cx := math.Sincos(.18 + angle*.73)
	sy, cy := math.Sincos(.22 + angle)
	sz, cz := math.Sincos(angle*.35 - .25)
	rotate := func(v knotVec) knotVec {
		y, z := v.y*cx-v.z*sx, v.y*sx+v.z*cx
		x := v.x*cy + z*sy
		return knotVec{x*cz - y*sz, x*sz + y*cz, z*cy - v.x*sy}
	}
	type cell struct {
		depth float64
		shade int
		char  byte
	}
	colors := codeKnotColors()
	pixels := make([]cell, width*height)
	scale := .49 * math.Min(float64(width)/2, float64(height))
	for _, sample := range codeKnotMesh() {
		v := rotate(sample.point)
		depth := 4 / (4 - v.z)
		x := int(math.Floor(float64(width)*.5 + 2*scale*v.x*depth))
		y := int(math.Floor(float64(height)*.5 - scale*v.y*depth))
		if x < 0 || y < 0 || x >= width || y >= height {
			continue
		}
		dst := &pixels[y*width+x]
		if depth <= dst.depth {
			continue
		}
		n := rotate(sample.normal)
		light := max(0., -.46*n.x+.69*n.y+.56*n.z)
		glint := max(0., -.26*n.x+.39*n.y+.88*n.z)
		glint *= glint
		glint *= glint
		value := max(0., min(1., .12+.15*v.z+.59*light+.3*glint*glint+.12*(1-n.z)))
		*dst = cell{depth, int(value*float64(len(colors)-1) + .5), ink[int(value*float64(len(ink)-1)+.5)]}
	}

	// Reserve plain cells in layout. Only the paint pass sees the ANSI
	// gradient, as in Orbit. Each row resets its color before the prompt.
	scanline := ui.TransformFunc(func(_ string, row int64) (string, error) {
		var out strings.Builder
		last := -1
		for x, p := range pixels[int(row)*width : (int(row)+1)*width] {
			if p.char == 0 {
				if (x*7919+int(row)*113+x*int(row)*73)%487 > 5 {
					out.WriteByte(' ')
					continue
				}
				p.char, p.shade = '.', 0
				if math.Sin(float64(x+int(row))+angle*2) > .8 {
					p.char, p.shade = '+', len(colors)/2
				}
			}
			if p.shade != last {
				out.WriteString(colors[p.shade])
				last = p.shade
			}
			out.WriteByte(p.char)
		}
		out.WriteString("\x1b[0m")
		return out.String(), nil
	})
	art := ui.Transform(scanline, strings.Repeat(".", width)+strings.Repeat("\n.", height-1))
	return ui.Box(ui.Style{"width": width, "height": height, "flexShrink": 0}, art)
}
