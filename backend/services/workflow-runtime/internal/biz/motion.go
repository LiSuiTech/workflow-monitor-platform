package biz

import (
	"workflow-monitor-platform/pkg/domain"
)

const (
	coarseScale  = 16
	fineScale    = 4
	coarseRad    = 24 // 1/16 尺度搜索半径（对应原图 ±384 像素）
	coarseMaxSAD = 35.0
)

func pointGray(rgb []byte, width, height, scale int) (int, int, []byte) {
	gw, gh := width/scale, height/scale
	out := make([]byte, gw*gh)
	for y := 0; y < gh; y++ {
		sy := y * scale
		if sy >= height {
			sy = height - 1
		}
		for x := 0; x < gw; x++ {
			sx := x * scale
			if sx >= width {
				sx = width - 1
			}
			i := (sy*width + sx) * 3
			out[y*gw+x] = byte((int(rgb[i])*77 + int(rgb[i+1])*150 + int(rgb[i+2])*29) >> 8)
		}
	}
	return gw, gh, out
}

func patchSADGrid(src, dst []byte, sw, sh, dw, dh, x1, y1, pw, ph, dx, dy, stride int) (float64, bool) {
	sx, sy := x1+dx, y1+dy
	if x1 < 0 || y1 < 0 || x1+pw > sw || y1+ph > sh || sx < 0 || sy < 0 || sx+pw > dw || sy+ph > dh {
		return 0, false
	}
	var sum, n int
	for r := 0; r < ph; r += stride {
		srow := (y1+r)*sw + x1
		drow := (sy+r)*dw + sx
		for c := 0; c < pw; c += stride {
			d := int(src[srow+c]) - int(dst[drow+c])
			if d < 0 {
				d = -d
			}
			sum += d
			n++
		}
	}
	if n == 0 {
		return 0, false
	}
	return float64(sum) / float64(n), true
}

// estimateCameraShiftPixels 估计画面整体从 srcRGB 平移到 dstRGB 的原图像素偏移 (dx, dy)。
// 使用整幅中央大区域粗搜（1/16 尺度）+ 局部精搜（1/4 尺度，4px 精度），避免小块锁到重复标线；
// 匹配失败时返回 ok=false，调用方回退零偏移展示，绝不因匹配失败丢弃目标框。
func estimateCameraShiftPixels(srcRGB, dstRGB []byte, width, height int) (int, int, bool) {
	if width <= 0 || height <= 0 || len(srcRGB) != width*height*3 || len(dstRGB) != width*height*3 {
		return 0, 0, false
	}
	sw, sh, src16 := pointGray(srcRGB, width, height, coarseScale)
	_, _, dst16 := pointGray(dstRGB, width, height, coarseScale)
	if sw < 40 || sh < 30 {
		return 0, 0, false
	}
	tw16, th16 := sw*4/5, sh*19/25
	gx, gy := (sw-tw16)/2, (sh-th16)/2

	bestSAD := 1e9
	secondSAD := 1e9
	bx, by := 0, 0
	found := false
	for dy := -coarseRad; dy <= coarseRad; dy += 2 {
		for dx := -coarseRad; dx <= coarseRad; dx += 2 {
			sad, ok := patchSADGrid(src16, dst16, sw, sh, sw, sh, gx, gy, tw16, th16, dx, dy, 2)
			if !ok {
				continue
			}
			if !found || sad < bestSAD {
				if found && (absInt(dx-bx) >= 4 || absInt(dy-by) >= 4) && bestSAD < secondSAD {
					secondSAD = bestSAD
				}
				bestSAD, bx, by, found = sad, dx, dy, true
			} else if (absInt(dx-bx) >= 4 || absInt(dy-by) >= 4) && sad < secondSAD {
				secondSAD = sad
			}
		}
	}
	if !found || bestSAD > coarseMaxSAD {
		return 0, 0, false
	}
	// 周期纹理（斑马线/棋盘格）容易出现多个相近 SAD 峰值；次优峰接近最优峰时视为歧义，放弃平移猜测。
	if bestSAD >= 3.0 && secondSAD < bestSAD*1.2+1.0 {
		return 0, 0, false
	}

	minV, maxV := 255, 0
	for r := 0; r < th16; r += 2 {
		for c := 0; c < tw16; c += 2 {
			v := int(src16[(gy+r)*sw+(gx+c)])
			if v < minV {
				minV = v
			}
			if v > maxV {
				maxV = v
			}
		}
	}
	if maxV-minV < 15 {
		return 0, 0, false
	}

	fw, fh, src4 := pointGray(srcRGB, width, height, fineScale)
	_, _, dst4 := pointGray(dstRGB, width, height, fineScale)
	fgx, fgy := (gx*coarseScale)/fineScale, (gy*coarseScale)/fineScale
	fpw, fph := (tw16*coarseScale)/fineScale, (th16*coarseScale)/fineScale
	cx0, cy0 := (bx*coarseScale)/fineScale, (by*coarseScale)/fineScale

	bestFine := 1e9
	fx, fy := cx0, cy0
	fineFound := false
	for dy := cy0 - 5; dy <= cy0+5; dy++ {
		for dx := cx0 - 5; dx <= cx0+5; dx++ {
			sad, ok := patchSADGrid(src4, dst4, fw, fh, fw, fh, fgx, fgy, fpw, fph, dx, dy, 2)
			if ok && sad < bestFine {
				bestFine, fx, fy, fineFound = sad, dx, dy, true
			}
		}
	}
	if !fineFound || bestFine > coarseMaxSAD {
		return bx * coarseScale, by * coarseScale, true
	}
	return fx * fineScale, fy * fineScale, true
}

// shiftBBoxPixels 按原图像素偏移平移归一化框并裁剪到画面内；完全移出画面时返回 false。
func shiftBBoxPixels(b domain.BBox, dxPx, dyPx float64, width, height int) (domain.BBox, bool) {
	if width <= 0 || height <= 0 {
		return b, true
	}
	b.X += dxPx / float64(width)
	b.Y += dyPx / float64(height)
	if b.X < 0 {
		b.Width += b.X
		b.X = 0
	}
	if b.Y < 0 {
		b.Height += b.Y
		b.Y = 0
	}
	if b.X+b.Width > 1 {
		b.Width = 1 - b.X
	}
	if b.Y+b.Height > 1 {
		b.Height = 1 - b.Y
	}
	if b.Width <= 0.001 || b.Height <= 0.001 {
		return b, false
	}
	return b, true
}

func absInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}
