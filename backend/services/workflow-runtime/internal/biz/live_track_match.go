package biz

import (
	"math"
	"sort"
)

// grayImg 是预览帧的低分辨率灰度图，仅用于预览框跟踪。
type grayImg struct {
	w, h int
	px   []byte
}

const trackGrayWidth = 480

func trackScale(width int) int {
	s := width / trackGrayWidth
	if s < 1 {
		s = 1
	}
	return s
}

func makeGray(rgb []byte, width, height, s int) *grayImg {
	gw, gh := width/s, height/s
	g := &grayImg{w: gw, h: gh, px: make([]byte, gw*gh)}
	o := s / 2
	lum := func(i int) int { return (int(rgb[i])*77 + int(rgb[i+1])*150 + int(rgb[i+2])*29) >> 8 }
	for y := 0; y < gh; y++ {
		r0 := y * s * width * 3
		r1 := (y*s + o) * width * 3
		for x := 0; x < gw; x++ {
			a, b := x*s*3, (x*s+o)*3
			if o == 0 {
				g.px[y*gw+x] = byte(lum(r0 + a))
				continue
			}
			g.px[y*gw+x] = byte((lum(r0+a) + lum(r0+b) + lum(r1+a) + lum(r1+b)) >> 2)
		}
	}
	return g
}

// patch 是从某一帧取出的稀疏采样模板，坐标相对模板原点。
type patch struct {
	x0, y0, w, h int
	off          []int32
	val          []int16
	contrast     float64
}

func newPatch(g *grayImg, x0, y0, w, h, maxSide int) *patch {
	if x0 < 0 {
		w += x0
		x0 = 0
	}
	if y0 < 0 {
		h += y0
		y0 = 0
	}
	if x0+w > g.w {
		w = g.w - x0
	}
	if y0+h > g.h {
		h = g.h - y0
	}
	if w < 3 || h < 3 {
		return nil
	}
	p := &patch{x0: x0, y0: y0, w: w, h: h}
	nx, ny := w, h
	if nx > maxSide {
		nx = maxSide
	}
	if ny > maxSide {
		ny = maxSide
	}
	var sum, sq float64
	for j := 0; j < ny; j++ {
		y := j * h / ny
		for i := 0; i < nx; i++ {
			x := i * w / nx
			v := g.px[(y0+y)*g.w+x0+x]
			p.off = append(p.off, int32(y*g.w+x))
			p.val = append(p.val, int16(v))
			sum += float64(v)
			sq += float64(v) * float64(v)
		}
	}
	n := float64(len(p.val))
	mean := sum / n
	p.contrast = math.Sqrt(math.Max(0, sq/n-mean*mean))
	return p
}

// sad 返回模板平移 (dx,dy) 后的平均绝对差；越界返回 +Inf。
func (p *patch) sad(g *grayImg, dx, dy int, limit float64) float64 {
	x, y := p.x0+dx, p.y0+dy
	if x < 0 || y < 0 || x+p.w > g.w || y+p.h > g.h {
		return math.Inf(1)
	}
	base := g.px[y*g.w+x:]
	n := len(p.off)
	stop := math.MaxInt32
	if !math.IsInf(limit, 1) && limit < 1e6 {
		stop = int(limit * float64(n))
	}
	sum := 0
	for i, o := range p.off {
		d := int(base[o]) - int(p.val[i])
		if d < 0 {
			d = -d
		}
		sum += d
		if sum > stop {
			return math.Inf(1)
		}
	}
	return float64(sum) / float64(n)
}

// search 在 (cx,cy) 附近 ±r 内找最佳平移，bias 为偏离中心每像素的惩罚。
func (p *patch) search(g *grayImg, cx, cy, r, step int, bias float64) (int, int, float64, bool) {
	best, bestRaw := math.Inf(1), math.Inf(1)
	bx, by := cx, cy
	try := func(dx, dy int) {
		pen := bias * math.Hypot(float64(dx-cx), float64(dy-cy))
		if pen >= best {
			return
		}
		s := p.sad(g, dx, dy, best-pen)
		if s+pen < best {
			best, bestRaw, bx, by = s+pen, s, dx, dy
		}
	}
	try(cx, cy)
	for dy := -r; dy <= r; dy += step {
		for dx := -r; dx <= r; dx += step {
			try(cx+dx, cy+dy)
		}
	}
	if step > 1 && !math.IsInf(best, 1) {
		ox, oy := bx, by
		for dy := -step; dy <= step; dy++ {
			for dx := -step; dx <= step; dx++ {
				try(ox+dx, oy+dy)
			}
		}
	}
	return bx, by, bestRaw, !math.IsInf(best, 1)
}

func (p *patch) subpixel(g *grayImg, dx, dy int, c float64) (float64, float64) {
	fit := func(a, b float64) float64 {
		if math.IsInf(a, 1) || math.IsInf(b, 1) {
			return 0
		}
		den := a - 2*c + b
		if den <= 1e-6 {
			return 0
		}
		return math.Max(-0.5, math.Min(0.5, 0.5*(a-b)/den))
	}
	inf := math.Inf(1)
	return float64(dx) + fit(p.sad(g, dx-1, dy, inf), p.sad(g, dx+1, dy, inf)),
		float64(dy) + fit(p.sad(g, dx, dy-1, inf), p.sad(g, dx, dy+1, inf))
}

func frameDiff(a, b *grayImg) float64 {
	sum, n := 0, 0
	for i := 0; i < len(a.px); i += 7 {
		d := int(a.px[i]) - int(b.px[i])
		if d < 0 {
			d = -d
		}
		sum += d
		n++
	}
	if n == 0 {
		return 0
	}
	return float64(sum) / float64(n)
}

func histDiff(a, b *grayImg) float64 {
	var ha, hb [16]int
	n := 0
	for i := 0; i < len(a.px); i += 5 {
		ha[a.px[i]>>4]++
		hb[b.px[i]>>4]++
		n++
	}
	d := 0
	for i := range ha {
		d += absInt(ha[i] - hb[i])
	}
	if n == 0 {
		return 0
	}
	return float64(d) / float64(2*n)
}

// cameraMotion 用多个分散小块的中位数估计相邻帧的整体平移（灰度图像素）。
// cut 表示画面发生了无法用平移解释的突变（循环跳变、切镜）。
func cameraMotion(a, b *grayImg, hintX, hintY float64) (dx, dy float64, cut bool) {
	if a.w < 64 || a.h < 48 {
		return 0, 0, false
	}
	diff := frameDiff(a, b)
	if diff < 0.8 {
		return 0, 0, false
	}
	side := a.w / 12
	if side < 10 {
		side = 10
	}
	hx, hy := int(math.Round(hintX)), int(math.Round(hintY))
	r := a.w / 60
	if r < 5 {
		r = 5
	}
	var xs, ys []float64
	tried, failed := 0, 0
	for j := 0; j < 3; j++ {
		for i := 0; i < 4; i++ {
			x := a.w*(2*i+1)/8 - side/2
			y := a.h*(2*j+1)/6 - side/2
			p := newPatch(a, x, y, side, side, 10)
			if p == nil || p.contrast < 6 {
				continue
			}
			tried++
			bx, by, s, ok := p.search(b, hx, hy, r, 2, 0.15)
			if !ok || s > math.Max(14, p.contrast*0.9) {
				failed++
				continue
			}
			fx, fy := p.subpixel(b, bx, by, s)
			xs = append(xs, fx)
			ys = append(ys, fy)
		}
	}
	if tried >= 4 && failed*4 >= tried*3 && diff > 12 {
		return 0, 0, true
	}
	if diff > 20 && histDiff(a, b) > 0.25 {
		return 0, 0, true
	}
	if len(xs) < 3 {
		return 0, 0, false
	}
	sort.Float64s(xs)
	sort.Float64s(ys)
	return xs[len(xs)/2], ys[len(ys)/2], false
}
