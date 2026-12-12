package win32

import (
	"image"
	"image/color"
	"math"
)

func SidexisIcon(size int) *image.RGBA {
	canvas := image.NewRGBA(image.Rect(0, 0, size, size))
	samples := 4
	if size <= 32 {
		samples = 8
	}
	step := 16 / float64(size*samples)
	for row := range size {
		for col := range size {
			var red, green, blue, alpha int
			for dy := range samples {
				for dx := range samples {
					sample := brandSample((float64(col*samples+dx)+0.5)*step, (float64(row*samples+dy)+0.5)*step, size)
					red += int(sample.R)
					green += int(sample.G)
					blue += int(sample.B)
					alpha += int(sample.A)
				}
			}
			count := samples * samples
			canvas.SetRGBA(col, row, color.RGBA{uint8(red / count), uint8(green / count), uint8(blue / count), uint8(alpha / count)})
		}
	}
	return canvas
}

func brandSample(horizontal, vertical float64, size int) color.RGBA {
	cornerX := max(0, math.Abs(horizontal-8)-4)
	cornerY := max(0, math.Abs(vertical-8)-4)
	edge := 4 - math.Sqrt(cornerX*cornerX+cornerY*cornerY)
	if edge < 0 {
		return color.RGBA{}
	}
	light := 1 - vertical/16
	if edge < max(0.16, 0.85*16/float64(size)) {
		return color.RGBA{uint8(79 + 64*light), uint8(101 + 65*light), uint8(128 + 58*light), 255}
	}
	axis := 12.5
	weight := 0.87
	if size <= 24 {
		axis, weight = 12, 1
	}
	if math.Hypot(horizontal-axis, max(0, math.Abs(vertical-8)-4)) <= weight {
		return color.RGBA{uint8(65 + 71*light), uint8(199 + 51*light), uint8(193 + 35*light), 255}
	}
	centerX := horizontal - 7.125
	centerY := math.Abs(vertical - 8)
	distance := math.Hypot(centerX, centerY)
	if distance <= 1.46 {
		return color.RGBA{164, 255, 231, 255}
	}
	if (centerX <= centerY*0.5 && math.Abs(distance-4.125) <= weight) || math.Hypot(centerX-1.845, centerY-3.69) <= weight {
		return color.RGBA{uint8(61 + light*145), uint8(135 + light*109), 255, 255}
	}
	return color.RGBA{uint8(10 + 19*light), uint8(18 + 28*light), uint8(32 + 34*light), 255}
}
