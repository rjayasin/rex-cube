package main

import (
	"math"
	"runtime"
	"slices"
	"sync"
	"sync/atomic"
)

// The 3D view is drawn in software: a few hundred flat squares, each found
// per pixel by intersecting the pixel's ray with the square's plane. That gives
// exact perspective for the terminals' text with no triangles to set up.

type vec3 [3]float64

func (a vec3) dot(b vec3) float64 { return a[0]*b[0] + a[1]*b[1] + a[2]*b[2] }
func (a vec3) add(b vec3, t float64) vec3 {
	return vec3{a[0] + b[0]*t, a[1] + b[1]*t, a[2] + b[2]*t}
}
func (v Vec) f() vec3 { return vec3{float64(v[0]), float64(v[1]), float64(v[2])} }

type mat3 [3]vec3 // rows

func (m mat3) apply(v vec3) vec3 { return vec3{m[0].dot(v), m[1].dot(v), m[2].dot(v)} }
func (m mat3) mul(n mat3) (r mat3) {
	for i := range 3 {
		for j := range 3 {
			r[i][j] = m[i][0]*n[0][j] + m[i][1]*n[1][j] + m[i][2]*n[2][j]
		}
	}
	return r
}

var identity = mat3{{1, 0, 0}, {0, 1, 0}, {0, 0, 1}}

func rotation(a vec3, angle float64) mat3 {
	s, c := math.Sincos(angle)
	t := 1 - c
	return mat3{
		{c + a[0]*a[0]*t, a[0]*a[1]*t - a[2]*s, a[0]*a[2]*t + a[1]*s},
		{a[1]*a[0]*t + a[2]*s, c + a[1]*a[1]*t, a[1]*a[2]*t - a[0]*s},
		{a[2]*a[0]*t - a[1]*s, a[2]*a[1]*t + a[0]*s, c + a[2]*a[2]*t},
	}
}

func (m mat3) transpose() (r mat3) {
	for i := range 3 {
		for j := range 3 {
			r[i][j] = m[j][i]
		}
	}
	return r
}

// swing returns the axis and the angle, at most half a turn, of a rotation.
func (m mat3) swing() Swing {
	v := vec3{m[2][1] - m[1][2], m[0][2] - m[2][0], m[1][0] - m[0][1]} // the axis × 2 sin(angle)
	size, cos2 := math.Sqrt(v.dot(v)), m[0][0]+m[1][1]+m[2][2]-1
	angle := math.Atan2(size, cos2)
	if angle < 1e-6 {
		return Swing{}
	}
	if cos2 < -1.9 {
		// Near half a turn v vanishes, but m + 1 is then about 2 × axis × axis.
		k := 0
		for i := range 3 {
			if m[i][i] > m[k][k] {
				k = i
			}
		}
		n := vec3{m[0][k] + m[k][0], m[1][k] + m[k][1], m[2][k] + m[k][2]}
		n[k] -= cos2
		if n.dot(v) < 0 {
			angle = -angle
		}
		v, size = n, math.Sqrt(n.dot(n))
	}
	return Swing{vec3{}.add(v, 1/size), angle}
}

// matrix returns how far a move has turned its layers, for a progress of 0 to 1.
func (m Move) matrix(progress float64) mat3 {
	return rotation(m.Axis.f(), -math.Pi/2*float64(m.Turns)*progress)
}

// Swing is a rotation, in camera space.
type Swing struct {
	Axis  vec3
	Angle float64
}

type Camera struct{ Yaw, Pitch float64 }

var defaultCamera = Camera{Yaw: -0.52, Pitch: 0.44}

const (
	cameraDistance = 9.0
	cubeRadius     = 2.62 // from the center to a corner
	stickerHalf    = 0.46
	cornerRadius   = 0.14 // as a share of stickerHalf
)

func (c Camera) matrix() mat3 {
	return rotation(axisR.f(), c.Pitch).mul(rotation(axisU.f(), c.Yaw))
}

// quad is a square in camera space.
type quad struct {
	center, right, up, normal vec3
	half                      float64
	id                        int // the sticker's ID, or -1 for the cube's body
	side                      Vec // the side of the cube it is on
	tex                       *Texture
	color                     RGB
}

// Pose is what to draw: the cube, and how far through a move it is.
type Pose struct {
	Cube     Cube
	Move     *Move
	Progress float64 // 0 to 1
	Camera   Camera
	Swing    Swing // how far the view still is from Camera
	Textures [54]*Texture
	Upright  bool // draw each face's text the right way up, as the panes do
}

// view returns the rotation from the cube's space to the camera's.
func (p *Pose) view() mat3 {
	return rotation(p.Swing.Axis, p.Swing.Angle).mul(p.Camera.matrix())
}

func (p *Pose) quads() []quad {
	cam := p.view()
	turning := identity
	if p.Move != nil {
		turning = p.Move.matrix(p.Progress)
	}
	var out []quad
	add := func(pos, normal, up Vec, out_ float64, q quad) {
		m := cam
		if p.Move != nil && p.Move.Turning(pos) {
			m = cam.mul(turning)
		}
		q.side = normal
		q.normal, q.up, q.right = m.apply(normal.f()), m.apply(up.f()), m.apply(up.Cross(normal).f())
		q.center = m.apply(pos.f().add(normal.f(), out_))
		q.center[2] -= cameraDistance
		if q.normal.dot(q.center) < 0 { // it faces the camera
			out = append(out, q)
		}
	}
	// The body: each small cube's outer sides, and during a move the sides that
	// the turn exposes.
	for i := range 27 {
		pos := Vec{i%3 - 1, i/3%3 - 1, i/9 - 1}
		for _, f := range faces {
			next := Vec{pos[0] + f.normal[0], pos[1] + f.normal[1], pos[2] + f.normal[2]}
			outer := pos.Dot(f.normal) == 1
			if outer || p.Move != nil && p.Move.Turning(pos) != p.Move.Turning(next) {
				add(pos, f.normal, f.up, 0.5, quad{half: 0.5, id: -1, color: RGB{0x12, 0x12, 0x14}})
			}
		}
	}
	for id, s := range p.Cube {
		up := s.Up
		if p.Upright {
			for _, f := range faces {
				if f.normal == s.Normal {
					up = f.up
				}
			}
		}
		add(s.Pos, s.Normal, up, 0.505, quad{half: stickerHalf, id: id, tex: p.Textures[id], color: themes[id/9].Bg})
	}
	return out
}

func focalLength(w, h int) float64 {
	return 0.49 * float64(min(w, h)) * math.Sqrt(cameraDistance*cameraDistance-cubeRadius*cubeRadius) / cubeRadius
}

// Pick returns the sticker at a pixel, or -1, and the side of the cube that is
// there, which is zero beside the cube.
func (p *Pose) Pick(x, y float64, w, h int) (id int, side Vec) {
	f := focalLength(w, h)
	ray := vec3{(x - float64(w)/2) / f, -(y - float64(h)/2) / f, -1}
	id = -1
	nearest := math.Inf(1)
	for _, q := range p.quads() {
		t := q.center.dot(q.normal) / ray.dot(q.normal)
		hit := vec3{}.add(ray, t).add(q.center, -1)
		if t > 0 && t < nearest && math.Abs(hit.dot(q.right)) <= q.half && math.Abs(hit.dot(q.up)) <= q.half {
			id, side, nearest = q.id, q.side, t
		}
	}
	return id, side
}

// Render draws p as RGBA on a transparent background.
func (p *Pose) Render(w, h int) []uint8 {
	return new(buffers).render(p, w, h)
}

// buffers holds the memory for drawing a frame, to use again for the next. Motion
// would otherwise leave hundreds of megabytes a second to collect.
type buffers struct {
	pix   []uint8
	depth []float32
}

func (b *buffers) render(p *Pose, w, h int) []uint8 {
	if cap(b.depth) < w*h {
		b.pix, b.depth = make([]uint8, w*h*4), make([]float32, w*h)
	}
	b.pix, b.depth = b.pix[:w*h*4], b.depth[:w*h]
	clear(b.pix)
	clear(b.depth)
	drawQuads(p.quads(), b.pix, b.pix, b.depth, w, h)
	return b.pix
}

// drawQuads draws squares on pix, on every core. Their smooth edges blend with under.
// depth holds 1/distance, so 0 is infinitely far.
func drawQuads(quads []quad, pix, under []uint8, depth []float32, w, h int) {
	n := runtime.NumCPU() * 6
	parallel(n, func(i int) {
		for _, q := range quads {
			q.draw(pix, under, depth, w, h, h*i/n, h*(i+1)/n)
		}
	})
}

// parallel calls fn with 0 to n-1, on every core. Cores take the next number when they
// are done with one, as some are slower than others or busy with other programs.
func parallel(n int, fn func(i int)) {
	var next atomic.Int64
	var wg sync.WaitGroup
	for range min(n, runtime.NumCPU()) {
		wg.Go(func() {
			for i := int(next.Add(1)) - 1; i < n; i = int(next.Add(1)) - 1 {
				fn(i)
			}
		})
	}
	wg.Wait()
}

// Canvas holds a picture of the cube at rest. When only some terminals' contents have
// changed, it draws just their stickers again.
type Canvas struct {
	pix   []uint8
	body  []uint8 // the same without the stickers
	depth []float32
	w, h  int
	pose  Pose // what pix shows
}

// Draw brings the picture up to date with p, which isn't turning, and reports whether
// that changed it.
func (c *Canvas) Draw(p *Pose, w, h int) bool {
	was := c.pose
	c.pose = *p
	quads := p.quads()
	body := 0
	for quads[body].id < 0 {
		body++
	}
	stickers := quads[body:]

	same := *p
	same.Textures = was.Textures
	if c.pix != nil && w == c.w && h == c.h && same == was {
		stickers = slices.DeleteFunc(stickers, func(q quad) bool { return q.tex == was.Textures[q.id] })
		drawQuads(stickers, c.pix, c.body, c.depth, w, h)
		return len(stickers) > 0
	}
	c.w, c.h = w, h
	c.pix, c.depth = make([]uint8, w*h*4), make([]float32, w*h)
	drawQuads(quads[:body], c.pix, c.pix, c.depth, w, h)
	c.body = slices.Clone(c.pix)
	drawQuads(stickers, c.pix, c.body, c.depth, w, h)
	return true
}

// draw fills the rows y0 to y1 of the image with the square.
func (q *quad) draw(pix, under []uint8, depth []float32, w, h, y0, y1 int) {
	f := focalLength(w, h)
	cx, cy := float64(w)/2, float64(h)/2
	minX, minY, maxX, maxY := math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)
	for _, c := range [4][2]float64{{-1, -1}, {-1, 1}, {1, -1}, {1, 1}} {
		p := q.center.add(q.right, c[0]*q.half).add(q.up, c[1]*q.half)
		x, y := cx+f*p[0]/-p[2], cy-f*p[1]/-p[2]
		minX, maxX, minY, maxY = min(minX, x), max(maxX, x), min(minY, y), max(maxY, y)
	}
	x0, x1 := max(0, int(minX)), min(w, int(maxX)+2)
	y0, y1 = max(y0, int(minY)), min(y1, int(maxY)+2)
	if x0 >= x1 || y0 >= y1 {
		return
	}

	// How many pixels one unit of u or v covers, for smooth edges and for
	// choosing how small a copy of the texture to read.
	scale := f / -q.center[2] * q.half
	var tex *level
	if q.tex != nil {
		i := 0
		for i < len(q.tex.levels)-1 && float64(q.tex.levels[i].w) > 2*scale*1.5 {
			i++
		}
		tex = q.tex.levels[i]
	}
	light := 0.8 + 0.2*max(0, q.normal.dot(vec3{0.25, 0.45, 0.86}))
	plane := q.center.dot(q.normal)
	cr, cu := q.center.dot(q.right), q.center.dot(q.up)
	flat := [3]float64{float64(q.color[0]), float64(q.color[1]), float64(q.color[2])}

	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			ray := vec3{(float64(x) + 0.5 - cx) / f, -(float64(y) + 0.5 - cy) / f, -1}
			inv := ray.dot(q.normal) / plane // 1/distance
			i := y*w + x
			if inv <= 0 || float32(inv) < depth[i] {
				continue
			}
			u, v := (ray.dot(q.right)/inv-cr)/q.half, (ray.dot(q.up)/inv-cu)/q.half
			cover := 1.0
			if q.id < 0 {
				if math.Abs(u) > 1 || math.Abs(v) > 1 {
					continue
				}
			} else {
				// The distance outside a square with rounded corners.
				dx, dy := math.Abs(u)-1+cornerRadius, math.Abs(v)-1+cornerRadius
				d := math.Hypot(max(dx, 0), max(dy, 0)) - cornerRadius
				cover = min(max(0.5-d*scale, 0), 1)
				if cover == 0 {
					continue
				}
			}
			c := flat
			if tex != nil {
				// A margin keeps text clear of the rounded corners.
				if tu, tv := u*1.06, v*1.06; math.Abs(tu) < 1 && math.Abs(tv) < 1 {
					c = tex.sample((tu+1)/2, (1-tv)/2)
				}
			}
			p, below := pix[i*4:i*4+4], under[i*4:i*4+4]
			for k := range 3 {
				p[k] = uint8(float64(below[k])*(1-cover) + c[k]*light*cover)
			}
			p[3] = 255
			if cover > 0.5 {
				depth[i] = float32(inv)
			}
		}
	}
}
