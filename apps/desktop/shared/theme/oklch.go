package theme

import (
	"math"

	"github.com/egoist/mygo/ui"
)

// OKLCH is a color in Björn Ottosson's OKLCH space: L lightness 0–1, C
// chroma, H hue in degrees. Tokens are picked in it, where equal steps of L
// look equal, and stored as the sRGB they convert to.
type OKLCH struct{ L, C, H float64 }

// Color returns o in 8-bit sRGB, each channel clamped: the color a window
// draws, whose contrast the tests measure.
func (o OKLCH) Color() ui.Color {
	r, g, b := o.linear()
	return ui.RGB(encode(r), encode(g), encode(b))
}

// InGamut reports whether o is an sRGB color, so that Color does not clamp.
func (o OKLCH) InGamut() bool {
	r, g, b := o.linear()
	const e = 1e-4
	return r >= -e && r <= 1+e && g >= -e && g <= 1+e && b >= -e && b <= 1+e
}

func (o OKLCH) linear() (r, g, b float64) {
	h := o.H * math.Pi / 180
	a, bb := o.C*math.Cos(h), o.C*math.Sin(h)
	l := o.L + 0.3963377774*a + 0.2158037573*bb
	m := o.L - 0.1055613458*a - 0.0638541728*bb
	s := o.L - 0.0894841775*a - 1.2914855480*bb
	l, m, s = l*l*l, m*m*m, s*s*s
	r = +4.0767416621*l - 3.3077115913*m + 0.2309699292*s
	g = -1.2684380046*l + 2.6097574011*m - 0.3413193965*s
	b = -0.0041960863*l - 0.7034186147*m + 1.7076147010*s
	return r, g, b
}

// ToOKLCH returns c's OKLCH coordinates.
func ToOKLCH(c ui.Color) OKLCH {
	r, g, b := decode(c.R), decode(c.G), decode(c.B)
	l := math.Cbrt(0.4122214708*r + 0.5363325363*g + 0.0514459929*b)
	m := math.Cbrt(0.2119034982*r + 0.6806995451*g + 0.1073969566*b)
	s := math.Cbrt(0.0883024619*r + 0.2817188376*g + 0.6299787005*b)
	L := 0.2104542553*l + 0.7936177850*m - 0.0040720468*s
	A := 1.9779984951*l - 2.4285922050*m + 0.4505937099*s
	B := 0.0259040371*l + 0.7827717662*m - 0.8086757660*s
	h := math.Atan2(B, A) * 180 / math.Pi
	if h < 0 {
		h += 360
	}
	return OKLCH{L, math.Hypot(A, B), h}
}

// decode turns an sRGB channel into linear light.
func decode(v uint8) float64 {
	x := float64(v) / 255
	if x <= 0.04045 {
		return x / 12.92
	}
	return math.Pow((x+0.055)/1.055, 2.4)
}

// encode turns linear light into a clamped sRGB channel.
func encode(x float64) uint8 {
	x = min(max(x, 0), 1)
	if x <= 0.0031308 {
		x *= 12.92
	} else {
		x = 1.055*math.Pow(x, 1/2.4) - 0.055
	}
	return uint8(math.Round(x * 255))
}

// luminance is WCAG 2's relative luminance of c.
func luminance(c ui.Color) float64 {
	return 0.2126*decode(c.R) + 0.7152*decode(c.G) + 0.0722*decode(c.B)
}

// Contrast is WCAG 2's contrast ratio of two opaque colors, 1 to 21.
func Contrast(a, b ui.Color) float64 {
	la, lb := luminance(a), luminance(b)
	return (max(la, lb) + 0.05) / (min(la, lb) + 0.05)
}
