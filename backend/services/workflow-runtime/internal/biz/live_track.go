package biz

import (
	"math"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"

	"workflow-monitor-platform/pkg/domain"
)

// 预览框同步：只影响实时预览的展示，不参与识别、告警判定和告警截图。
const (
	defaultSyncMaxDelay = 0.40 // 秒
	syncHistory         = 4.0  // 灰度历史保留时长（秒）
	syncMaxBufferBytes  = 160 << 20
	syncMaxExtrap       = 0.6 // 纯速度外推上限（秒）
	syncMaxVisual       = 1.6 // 局部匹配跟踪上限（秒）
	syncIdleAfter       = 10.0
)

func liveSyncMaxDelay() float64 {
	if v, err := strconv.ParseFloat(strings.TrimSpace(os.Getenv("LIVE_SYNC_MAX_DELAY_MS")), 64); err == nil && v >= 0 {
		return math.Min(v/1000, 1.5)
	}
	return defaultSyncMaxDelay
}

func clampF(v, lo, hi float64) float64 { return math.Max(lo, math.Min(hi, v)) }

type syncFrame struct {
	seq        int
	id         string
	num        int64
	t          float64 // 平滑后的采集时间（秒）
	wall       float64
	rgb        []byte
	gray       *grayImg
	camX, camY float64 // 累计镜头位移（灰度像素）
}

type tbox struct{ cx, cy, w, h float64 }

type trkPos struct {
	seq    int
	cx, cy float64
}

type trkObs struct {
	f      *syncFrame
	det    domain.Detection
	b      tbox
	tpl    *patch
	path   []trkPos
	lost   bool
	vx, vy float64 // 视觉路径上的近期速度（扣除镜头）
}

type trk struct {
	obs      []*trkObs
	vx, vy   float64
	hasVel   bool
	misses   int
	endAt    float64 // >0 时在该采集时间之后不再显示
	lastSeen float64
}

func (k *trk) last() *trkObs { return k.obs[len(k.obs)-1] }

type liveSync struct {
	mu       sync.Mutex
	device   string
	stream   string
	gen      uint64
	cfg      string
	w, h, s  int
	frames   []*syncFrame
	seq      int
	shown    *syncFrame
	tracks   []*trk
	rounds   []float64
	interval float64
	latency  float64
	delay    float64
	maxDelay float64
	camVX    float64
	camVY    float64
	activeTo float64
	always   bool
	mixed    bool
	lastWall float64
	resets   int
	cacheSeq int
	cacheVer int
	ver      int
	cache    []domain.Detection
}

func newLiveSync() *liveSync { return &liveSync{maxDelay: liveSyncMaxDelay(), cacheSeq: -1} }

func (l *liveSync) reset() {
	l.frames, l.shown, l.tracks, l.rounds = nil, nil, nil, nil
	l.camVX, l.camVY = 0, 0
	l.ver++
	l.resets++
}

func (l *liveSync) active(now float64) bool { return l.always || now <= l.activeTo }

func (l *liveSync) touch(now float64) { l.activeTo = now + syncIdleAfter }

func (l *liveSync) latest() *syncFrame {
	if len(l.frames) == 0 {
		return nil
	}
	return l.frames[len(l.frames)-1]
}

func (l *liveSync) at(seq int) *syncFrame {
	if len(l.frames) == 0 {
		return nil
	}
	i := seq - l.frames[0].seq
	if i < 0 || i >= len(l.frames) {
		return nil
	}
	return l.frames[i]
}

func (l *liveSync) find(id string) *syncFrame {
	for i := len(l.frames) - 1; i >= 0; i-- {
		if l.frames[i].id == id {
			return l.frames[i]
		}
	}
	return nil
}

// push 接收一帧预览并选出此刻应显示的帧。rgb 由调用方保证不再修改。
func (l *liveSync) push(id string, rgb []byte, gray *grayImg, wall float64, camDX, camDY float64, cut bool) *syncFrame {
	prev := l.latest()
	num, _ := strconv.ParseInt(id, 10, 64)
	if prev != nil && (cut || wall-prev.wall > 2.0 || wall < prev.wall-0.5 || (num > 0 && prev.num > 0 && num <= prev.num)) {
		l.reset()
		prev = nil
	}
	l.seq++
	f := &syncFrame{seq: l.seq, id: id, num: num, t: wall, wall: wall, rgb: rgb, gray: gray}
	if prev != nil {
		f.camX, f.camY = prev.camX+camDX, prev.camY+camDY
		l.camVX, l.camVY = 0.5*l.camVX+0.5*camDX, 0.5*l.camVY+0.5*camDY
		// 解码输出可能成簇到达，按帧号平滑时间轴，再缓慢贴回真实时间。
		if num > 0 && prev.num > 0 && num-prev.num <= 10 {
			step := float64(num-prev.num) / l.fps()
			t := prev.t + step
			t += 0.05 * (wall - t)
			if math.Abs(wall-t) > 0.3 {
				t = wall
			}
			f.t = math.Max(t, prev.t+0.001)
		} else {
			f.t = math.Max(wall, prev.t+0.001)
		}
	}
	l.frames = append(l.frames, f)
	l.lastWall = wall

	target := 0.0
	if l.active(wall) {
		target = l.targetDelay()
	}
	if prev == nil || !l.active(wall) {
		l.delay = target
	} else {
		// 缓慢调整延迟，避免画面跳帧或长时间停顿。
		dt := f.t - prev.t
		l.delay += clampF(target-l.delay, -0.12*dt, 0.25*dt)
	}
	shown := l.pick(f.t - l.delay)
	if l.shown != nil && shown.seq < l.shown.seq {
		shown = l.shown
	}
	l.shown = shown

	for i := len(l.frames) - 1; i >= 0; i-- {
		fr := l.frames[i]
		if fr.rgb == nil {
			break
		}
		if fr.seq < shown.seq {
			fr.rgb = nil
		}
	}
	drop := 0
	for drop < len(l.frames)-1 && f.t-l.frames[drop].t > syncHistory && l.frames[drop].seq < shown.seq {
		l.frames[drop] = nil
		drop++
	}
	l.frames = l.frames[drop:]
	return shown
}

func (l *liveSync) fps() float64 { return livePreviewDecodeFPS() }

func (l *liveSync) pick(t float64) *syncFrame {
	chosen := l.latest()
	for i := len(l.frames) - 1; i >= 0; i-- {
		fr := l.frames[i]
		if fr.rgb == nil {
			break
		}
		chosen = fr
		if fr.t <= t+0.5/l.fps() {
			break
		}
	}
	return chosen
}

// targetDelay 尽量覆盖「识别耗时 + 识别间隔」，使显示帧落在两次识别之间；超出上限的部分交给单目标跟踪。
func (l *liveSync) targetDelay() float64 {
	if l.maxDelay <= 0 || l.interval <= 0 {
		return 0
	}
	limit := l.maxDelay
	if size := l.w * l.h * 3; size > 0 {
		limit = math.Min(limit, float64(syncMaxBufferBytes/size)/l.fps())
	}
	return clampF(l.latency+l.interval, 0, limit)
}

func (l *liveSync) toT(b domain.BBox) tbox {
	gw, gh := float64(l.w)/float64(l.s), float64(l.h)/float64(l.s)
	return tbox{(b.X + b.Width/2) * gw, (b.Y + b.Height/2) * gh, b.Width * gw, b.Height * gh}
}

func (l *liveSync) toB(b tbox) (domain.BBox, bool) {
	gw, gh := float64(l.w)/float64(l.s), float64(l.h)/float64(l.s)
	x0, y0 := math.Max(0, b.cx-b.w/2), math.Max(0, b.cy-b.h/2)
	x1, y1 := math.Min(gw, b.cx+b.w/2), math.Min(gh, b.cy+b.h/2)
	if x1 <= x0 || y1 <= y0 || (x1-x0)*(y1-y0) < 0.3*b.w*b.h {
		return domain.BBox{}, false
	}
	return domain.BBox{X: x0 / gw, Y: y0 / gh, Width: (x1 - x0) / gw, Height: (y1 - y0) / gh}, true
}

func (l *liveSync) nearEdge(b tbox) bool {
	gw, gh := float64(l.w)/float64(l.s), float64(l.h)/float64(l.s)
	m := 0.02 * gw
	return b.cx-b.w/2 < m || b.cy-b.h/2 < m || b.cx+b.w/2 > gw-m || b.cy+b.h/2 > gh-m
}

func (l *liveSync) newObs(f *syncFrame, d domain.Detection) *trkObs {
	o := &trkObs{f: f, det: d, b: l.toT(d.BBox)}
	o.path = []trkPos{{f.seq, o.b.cx, o.b.cy}}
	if f.gray != nil {
		w, h := o.b.w*0.85, o.b.h*0.85
		p := newPatch(f.gray, int(math.Round(o.b.cx-w/2)), int(math.Round(o.b.cy-h/2)), int(math.Round(w)), int(math.Round(h)), 10)
		if p != nil && p.contrast >= 8 && float64(p.w*p.h) > 0.6*w*h {
			o.tpl = p
		}
	}
	if o.tpl == nil {
		o.lost = true
	}
	return o
}

// follow 用局部模板匹配把一次识别的位置逐帧推进到目标帧。
func (l *liveSync) follow(k *trk, o *trkObs, to *syncFrame) (float64, float64, bool) {
	if to.seq == o.f.seq {
		return o.b.cx, o.b.cy, o.tpl != nil
	}
	if to.seq < o.f.seq {
		return 0, 0, false
	}
	if i := to.seq - o.f.seq; i < len(o.path) {
		return o.path[i].cx, o.path[i].cy, true
	}
	for !o.lost && o.path[len(o.path)-1].seq < to.seq {
		cur := o.path[len(o.path)-1]
		a, b := l.at(cur.seq), l.at(cur.seq+1)
		if a == nil || b == nil || b.gray == nil || b.t-o.f.t > syncMaxVisual {
			o.lost = true
			break
		}
		dt := b.t - a.t
		vx, vy := k.vx, k.vy
		if len(o.path) > 3 {
			vx, vy = o.vx, o.vy
		}
		cdx, cdy := b.camX-a.camX, b.camY-a.camY
		px, py := cur.cx+cdx+vx*dt, cur.cy+cdy+vy*dt
		size := math.Max(o.b.w, o.b.h)
		r := int(clampF(size*0.35*math.Max(1, dt*25), 3, 10))
		step := 1
		if r > 5 {
			step = 2
		}
		bx, by, s, ok := o.tpl.search(b.gray, int(math.Round(px-o.b.cx)), int(math.Round(py-o.b.cy)), r, step, 0.6)
		if !ok || s > clampF(o.tpl.contrast*0.85, 16, 40) {
			o.lost = true
			break
		}
		fx, fy := o.tpl.subpixel(b.gray, bx, by, s)
		nx, ny := o.b.cx+fx, o.b.cy+fy
		o.path = append(o.path, trkPos{b.seq, nx, ny})
		j := len(o.path) - 6
		if j < 0 {
			j = 0
		}
		if ref := l.at(o.path[j].seq); ref != nil && b.t > ref.t {
			span := b.t - ref.t
			o.vx = (nx - o.path[j].cx - (b.camX - ref.camX)) / span
			o.vy = (ny - o.path[j].cy - (b.camY - ref.camY)) / span
		}
	}
	if i := to.seq - o.f.seq; i < len(o.path) {
		return o.path[i].cx, o.path[i].cy, true
	}
	return 0, 0, false
}

// predict 给出轨迹在观测 o 之后某帧的位置。
func (l *liveSync) predict(k *trk, o *trkObs, to *syncFrame) (tbox, bool) {
	b := o.b
	if to.seq == o.f.seq {
		return b, o.tpl != nil
	}
	if cx, cy, ok := l.follow(k, o, to); ok {
		b.cx, b.cy = cx, cy
		return b, true
	}
	base := o.path[len(o.path)-1]
	ref := o.f
	if fr := l.at(base.seq); fr != nil {
		ref = fr
	} else {
		base = o.path[0]
	}
	dt := clampF(to.t-ref.t, 0, syncMaxExtrap)
	b.cx = base.cx + (to.camX - ref.camX) + k.vx*dt
	b.cy = base.cy + (to.camY - ref.camY) + k.vy*dt
	return b, false
}

func tIoU(a, b tbox) (iou, contain float64) {
	ix := math.Min(a.cx+a.w/2, b.cx+b.w/2) - math.Max(a.cx-a.w/2, b.cx-b.w/2)
	iy := math.Min(a.cy+a.h/2, b.cy+b.h/2) - math.Max(a.cy-a.h/2, b.cy-b.h/2)
	if ix <= 0 || iy <= 0 {
		return 0, 0
	}
	in := ix * iy
	aa, bb := a.w*a.h, b.w*b.h
	return in / (aa + bb - in), in / math.Min(aa, bb)
}

func tDup(a, b tbox) bool {
	iou, c := tIoU(a, b)
	return iou >= 0.35 || c >= 0.6
}

func (l *liveSync) holdFor() float64 { return clampF(l.interval*1.6, 0.45, 0.9) }

// observe 把一轮识别结果并入轨迹。f 是这轮识别所用的那一帧，now 是结果到达时间。
func (l *liveSync) observe(f *syncFrame, dets []domain.Detection, now float64) {
	if n := len(l.rounds); n > 0 {
		gap := f.t - l.rounds[n-1]
		if gap <= 0 {
			return
		}
		if gap > 3 {
			l.tracks, l.rounds = nil, nil
		} else if l.interval == 0 {
			l.interval = gap
		} else {
			l.interval = 0.7*l.interval + 0.3*gap
		}
	}
	lat := clampF(now-f.wall, 0, 3)
	if l.latency == 0 {
		l.latency = lat
	} else {
		l.latency = 0.7*l.latency + 0.3*lat
	}
	l.rounds = append(l.rounds, f.t)
	if len(l.rounds) > 16 {
		l.rounds = l.rounds[len(l.rounds)-16:]
	}
	l.ver++

	sorted := append([]domain.Detection(nil), dets...)
	sort.SliceStable(sorted, func(i, j int) bool { return sorted[i].Confidence > sorted[j].Confidence })
	var obs []*trkObs
	for _, d := range sorted {
		b := l.toT(d.BBox)
		if b.w <= 0 || b.h <= 0 {
			continue
		}
		dup := false
		for _, o := range obs {
			if tDup(o.b, b) {
				dup = true
				break
			}
		}
		if !dup {
			obs = append(obs, l.newObs(f, d))
		}
	}

	type cand struct {
		k, o int
		cost float64
	}
	preds := make([]tbox, len(l.tracks))
	vis := make([]bool, len(l.tracks))
	for i, k := range l.tracks {
		preds[i], vis[i] = l.predict(k, k.last(), f)
	}
	usedK, usedO := make([]bool, len(l.tracks)), make([]bool, len(obs))
	assign := func(loose bool) {
		var cs []cand
		for i, k := range l.tracks {
			if usedK[i] {
				continue
			}
			last := k.last()
			dt := f.t - last.f.t
			p := preds[i]
			for j, o := range obs {
				if usedO[j] {
					continue
				}
				rw, rh := o.b.w/p.w, o.b.h/p.h
				if rw < 0.5 || rw > 2 || rh < 0.5 || rh > 2 {
					continue
				}
				size := math.Max(math.Max(p.w, p.h), math.Max(o.b.w, o.b.h))
				dist := math.Hypot(o.b.cx-p.cx, o.b.cy-p.cy) / size
				same := last.det.Label == o.det.Label
				var gate float64
				switch {
				case loose:
					// 没有速度或视觉跟踪失败的目标：允许前后框不重叠。
					if vis[i] || !same {
						continue
					}
					gate = clampF(1.0+6*dt, 1.2, 3.5)
					if k.hasVel {
						gate = 1.6
					}
				case vis[i]:
					gate = 0.6
				case k.hasVel:
					gate = clampF(0.7+dt, 0.8, 1.3)
				default:
					gate = 0.7
				}
				iou, _ := tIoU(p, o.b)
				if !same && iou < 0.3 {
					continue
				}
				if dist > gate && iou < 0.2 {
					continue
				}
				cost := dist + 0.5*(math.Abs(math.Log(rw))+math.Abs(math.Log(rh)))
				if !same {
					cost += 0.3
				}
				if k.misses > 0 {
					cost += 0.15
				}
				if loose && last.tpl != nil && f.gray != nil {
					_, _, s, ok := last.tpl.search(f.gray, int(math.Round(o.b.cx-last.b.cx)), int(math.Round(o.b.cy-last.b.cy)), 3, 1, 0)
					if ok {
						if s > clampF(last.tpl.contrast*1.1, 22, 50) {
							continue
						}
						cost += s / 40
					}
				}
				cs = append(cs, cand{i, j, cost})
			}
		}
		sort.SliceStable(cs, func(a, b int) bool { return cs[a].cost < cs[b].cost })
		for _, c := range cs {
			if usedK[c.k] || usedO[c.o] {
				continue
			}
			usedK[c.k], usedO[c.o] = true, true
			l.link(l.tracks[c.k], obs[c.o])
		}
	}
	assign(false)
	assign(true)

	kept := l.tracks[:0]
	for i, k := range l.tracks {
		if !usedK[i] {
			k.misses++
			last := k.last()
			p := preds[i]
			size := math.Max(p.w, p.h)
			end := last.f.t + l.holdFor()
			moving := math.Hypot(k.vx, k.vy)*math.Max(l.interval, 0.2) > 0.3*size
			ghost := false
			for j, o := range obs {
				d := math.Hypot(o.b.cx-p.cx, o.b.cy-p.cy)
				if tDup(p, o.b) || (!usedO[j] && d < 2.5*size && (moving || !vis[i])) {
					ghost = true
					break
				}
			}
			if vis[i] && !moving {
				// 局部匹配仍确认目标在原处时，多容忍一次漏检。
				end = last.f.t + clampF(l.interval*2.6, 0.6, 1.2)
			}
			if ghost || l.nearEdge(p) || (last.tpl != nil && !vis[i]) {
				end = math.Min(end, last.f.t+0.5*math.Min(f.t-last.f.t, 0.3))
			} else if moving {
				end = math.Min(end, last.f.t+math.Max(0.35, 1.2*l.interval))
			}
			k.endAt = end
			if f.t-end > l.maxDelay+0.3 {
				continue
			}
		}
		kept = append(kept, k)
	}
	l.tracks = kept
	for j, o := range obs {
		if !usedO[j] {
			l.tracks = append(l.tracks, &trk{obs: []*trkObs{o}, lastSeen: f.t})
		}
	}
}

func (l *liveSync) link(k *trk, o *trkObs) {
	prev := k.last()
	dt := o.f.t - prev.f.t
	mx := o.b.cx - prev.b.cx - (o.f.camX - prev.f.camX)
	my := o.b.cy - prev.b.cy - (o.f.camY - prev.f.camY)
	// 检测框自身的抖动不当作运动。
	if math.Hypot(mx, my) < math.Max(1.0, 0.08*math.Max(o.b.w, o.b.h)) {
		mx, my = 0, 0
	}
	vx, vy := mx/dt, my/dt
	if k.hasVel {
		k.vx, k.vy = 0.4*k.vx+0.6*vx, 0.4*k.vy+0.6*vy
	} else {
		k.vx, k.vy, k.hasVel = vx, vy, true
	}
	k.obs = append(k.obs, o)
	if len(k.obs) > 6 {
		k.obs = k.obs[len(k.obs)-6:]
	}
	k.misses, k.endAt, k.lastSeen = 0, 0, o.f.t
}

func lerpBox(a, b tbox, u float64) tbox {
	return tbox{a.cx + (b.cx-a.cx)*u, a.cy + (b.cy-a.cy)*u, a.w + (b.w-a.w)*u, a.h + (b.h-a.h)*u}
}

// boxAt 计算轨迹在显示帧 f 上的位置。
func (l *liveSync) boxAt(k *trk, f *syncFrame) (tbox, *trkObs, bool) {
	first := k.obs[0]
	if f.seq < first.f.seq {
		// 新出现的目标向前补一小段，缩短出现滞后。
		lead := first.f.t - f.t
		if lead > math.Min(0.25, l.interval*0.6) {
			return tbox{}, nil, false
		}
		b := first.b
		b.cx += f.camX - first.f.camX - k.vx*lead
		b.cy += f.camY - first.f.camY - k.vy*lead
		return b, first, true
	}
	for i := len(k.obs) - 1; i >= 0; i-- {
		a := k.obs[i]
		if a.f.seq > f.seq {
			continue
		}
		if a.f.seq == f.seq {
			return a.b, a, true
		}
		if i+1 < len(k.obs) {
			b := k.obs[i+1]
			u := (f.t - a.f.t) / (b.f.t - a.f.t)
			out := lerpBox(a.b, b.b, u)
			// 在扣除镜头位移的坐标系里插值，再加回当前帧的镜头位移。
			out.cx = a.b.cx - a.f.camX + u*((b.b.cx-b.f.camX)-(a.b.cx-a.f.camX)) + f.camX
			out.cy = a.b.cy - a.f.camY + u*((b.b.cy-b.f.camY)-(a.b.cy-a.f.camY)) + f.camY
			// 有可靠的局部跟踪时沿实际路径走，并把末端误差摊到整段。
			if ex, ey, ok := l.follow(k, a, b.f); ok {
				errX, errY := b.b.cx-ex, b.b.cy-ey
				if math.Hypot(errX, errY) < 0.5*math.Max(b.b.w, b.b.h) {
					if cx, cy, ok := l.follow(k, a, f); ok {
						out.cx, out.cy = cx+u*errX, cy+u*errY
					}
				}
			}
			src := a
			if u >= 0.5 {
				src = b
			}
			return out, src, true
		}
		age := f.t - a.f.t
		if k.endAt > 0 && f.t > k.endAt {
			return tbox{}, nil, false
		}
		if age > clampF(l.interval*2.5+0.4, 1.2, 2.2) {
			return tbox{}, nil, false
		}
		b, ok := l.predict(k, a, f)
		if !ok && a.tpl != nil && age > math.Max(0.5, l.interval+0.2) {
			return tbox{}, nil, false
		}
		return b, a, true
	}
	return tbox{}, nil, false
}

func (l *liveSync) render(f *syncFrame) []domain.Detection {
	if f == nil {
		return nil
	}
	if l.cacheSeq == f.seq && l.cacheVer == l.ver {
		return append([]domain.Detection(nil), l.cache...)
	}
	type item struct {
		b   tbox
		det domain.Detection
		key float64
	}
	items := make([]item, 0, len(l.tracks))
	for _, k := range l.tracks {
		b, o, ok := l.boxAt(k, f)
		if !ok {
			continue
		}
		key := o.det.Confidence - math.Abs(f.t-o.f.t)
		if k.misses > 0 && f.t > k.lastSeen {
			key -= 2
		}
		items = append(items, item{b, o.det, key})
	}
	sort.SliceStable(items, func(i, j int) bool { return items[i].key > items[j].key })
	var kept []tbox
	var out []domain.Detection
	for _, it := range items {
		dup := false
		for _, kb := range kept {
			if tDup(kb, it.b) {
				dup = true
				break
			}
		}
		if dup {
			continue
		}
		bb, ok := l.toB(it.b)
		if !ok {
			continue
		}
		kept = append(kept, it.b)
		it.det.BBox = bb
		out = append(out, it.det)
	}
	l.cacheSeq, l.cacheVer, l.cache = f.seq, l.ver, out
	return append([]domain.Detection(nil), out...)
}
