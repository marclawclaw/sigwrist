package main

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/color"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"net/http"
	"slices"
	"sort"
	"strconv"
	"sync"

	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp"
)

// Pictures for the watch: scaled down to the pixel and dithered to the few colours it has.

// Picture tells the watch that a message has one, and its size so that it can keep the room free.
type Picture struct {
	W       int    `json:"w"` // 0 if unknown
	H       int    `json:"h"`
	Caption string `json:"caption"` // what else there is to read; the message's text also says "Photo"
}

// canShow says whether a kind of picture can be read here.
func canShow(contentType string) bool {
	return slices.Contains([]string{"image/jpeg", "image/png", "image/gif", "image/webp"}, contentType)
}

// pictureOf returns nil if a message has nothing to look at.
func pictureOf(e *Entry) *Picture {
	if e.File == "" {
		return nil
	}
	p := &Picture{W: e.Width, H: e.Height, Caption: shorten(e.Text, 1000)}
	if p.W <= 0 || p.H <= 0 || p.W > 1<<16 || p.H > 1<<16 {
		p.W, p.H = 0, 0
	}
	return p
}

const (
	maxPictureBytes  = 20 << 20
	maxPicturePixels = 13_000_000 // Signal makes photos no bigger than 4096 x 3072
	maxPictureCache  = 200
)

// pictures remembers what was made lately. Only one is made at a time, as big photos need memory.
type pictures struct {
	work  sync.Mutex
	mu    sync.Mutex
	made  map[string]*WatchPicture
	tones map[string]*tone
	// The photo somebody is looking at closely: every move on the watch asks for another part of it
	closeUp    image.Image
	closeUpKey string
}

// forget is for when somebody leaves. For the others the pictures are just made again.
func (p *pictures) forget() {
	p.work.Lock()
	defer p.work.Unlock()
	p.mu.Lock()
	defer p.mu.Unlock()
	p.made, p.tones, p.closeUp, p.closeUpKey = nil, nil, nil, ""
}

const maxCloseUp = 1600 // pixels, the longer side

// WatchPicture has 16 bytes of palette (not with two colours), then the rows from the top.
type WatchPicture struct {
	W    int    `json:"w"`
	H    int    `json:"h"`
	Data string `json:"data"` // base64
}

func (b *Bridge) apiPicture(w http.ResponseWriter, r *http.Request, a *Account) error {
	_, room, err := b.chatOf(r, a)
	if err != nil {
		return err
	}
	msg, err := strconv.ParseInt(r.PathValue("msg"), 10, 64)
	if err != nil {
		return errNotFound
	}
	q := r.URL.Query()
	number := func(name string) int { n, _ := strconv.Atoi(q.Get(name)); return n }
	width, height := number("w"), number("h")
	// With cw and ch only this part of the picture, which is then exactly w by h as a whole
	part := image.Rect(number("x"), number("y"), number("x")+number("cw"), number("y")+number("ch"))
	closer := !part.Empty()
	if closer {
		if width > maxCloseUp || height > maxCloseUp || !part.In(image.Rect(0, 0, width, height)) || part.Dx() > 260 || part.Dy() > 260 {
			return userError("bad_request")
		}
	} else if width < 8 || height < 8 || width > 260 || height > 260 {
		return userError("bad_request")
	}
	e, err := a.chats.entry(msg)
	if err != nil {
		return err
	} else if e.Chat != room || e.File == "" {
		return errNotFound
	}
	mono := q.Get("colors") == "2"
	photo := fmt.Sprint(a.User, " ", msg)
	key := fmt.Sprint(photo, " ", width, "x", height, " ", part, " ", mono)
	b.pictures.mu.Lock()
	out := b.pictures.made[key]
	b.pictures.mu.Unlock()
	if out == nil {
		b.pictures.work.Lock()
		defer b.pictures.work.Unlock()
		img := b.pictures.closeUp
		if !closer || b.pictures.closeUpKey != photo {
			if img, err = b.loadPicture(e.File); err != nil {
				a.log.Warn().Err(err).Msg("Cannot show picture")
				return errNotFound
			}
		}
		if closer && b.pictures.closeUpKey != photo {
			img = reduce(img, maxCloseUp)
			b.pictures.closeUp, b.pictures.closeUpKey = img, photo
		}
		// The same colours for every part and size of a photo, so that the watch can mix them on its screen
		look := b.pictures.tones[photo]
		if look == nil {
			look = toneOf(img)
			if b.pictures.tones == nil || len(b.pictures.tones) >= maxPictureCache {
				b.pictures.tones = map[string]*tone{}
			}
			b.pictures.tones[photo] = look
		}
		if closer {
			out = partForPebble(img, width, height, part, look, mono)
		} else {
			out = forPebble(img, width, height, look, mono)
		}
		b.pictures.mu.Lock()
		if b.pictures.made == nil || len(b.pictures.made) >= maxPictureCache {
			b.pictures.made = map[string]*WatchPicture{}
		}
		b.pictures.made[key] = out
		b.pictures.mu.Unlock()
	}
	reply(w, out)
	return nil
}

func (b *Bridge) loadPicture(name string) (image.Image, error) {
	root, err := b.signalFiles()
	if err != nil {
		return nil, err
	}
	defer root.Close()
	f, err := root.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxPictureBytes+1))
	if err != nil {
		return nil, err
	} else if len(data) > maxPictureBytes {
		return nil, errors.New("too big")
	}
	return decodePicture(data)
}

func decodePicture(data []byte) (image.Image, error) {
	c, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, err
	} else if c.Width <= 0 || c.Height <= 0 || c.Width*c.Height > maxPicturePixels {
		return nil, errors.New("too many pixels")
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	return upright(img, orientation(data)), nil
}

// orientation finds out how a camera was held, from 1 (upright) to 8. Photos are stored as the sensor saw them.
func orientation(jpeg []byte) int {
	if len(jpeg) < 4 || jpeg[0] != 0xff || jpeg[1] != 0xd8 {
		return 1
	}
	for at := 2; at+4 <= len(jpeg) && jpeg[at] == 0xff && jpeg[at+1] != 0xda; {
		size := int(binary.BigEndian.Uint16(jpeg[at+2:]))
		if size < 2 || at+2+size > len(jpeg) {
			return 1
		}
		if part := jpeg[at+4 : at+2+size]; jpeg[at+1] == 0xe1 && len(part) > 14 && string(part[:6]) == "Exif\x00\x00" {
			tiff := part[6:]
			var order binary.ByteOrder = binary.BigEndian
			if tiff[0] == 'I' {
				order = binary.LittleEndian
			}
			dir := int(order.Uint32(tiff[4:]))
			if dir < 8 || dir+2 > len(tiff) {
				return 1
			}
			for i, n := dir+2, int(order.Uint16(tiff[dir:])); n > 0 && i+12 <= len(tiff); i, n = i+12, n-1 {
				if order.Uint16(tiff[i:]) == 0x0112 {
					if o := int(order.Uint16(tiff[i+8:])); o >= 1 && o <= 8 {
						return o
					}
				}
			}
			return 1
		}
		at += 2 + size
	}
	return 1
}

type turned struct {
	image.Image
	how int
}

func (t turned) Bounds() image.Rectangle {
	b := t.Image.Bounds()
	if t.how >= 5 {
		return image.Rect(0, 0, b.Dy(), b.Dx())
	}
	return image.Rect(0, 0, b.Dx(), b.Dy())
}

func (t turned) At(x, y int) color.Color {
	b := t.Image.Bounds()
	r, d := b.Dx()-1, b.Dy()-1
	switch t.how {
	case 2:
		x = r - x
	case 3:
		x, y = r-x, d-y
	case 4:
		y = d - y
	case 5:
		x, y = y, x
	case 6:
		x, y = y, d-x
	case 7:
		x, y = r-y, d-x
	case 8:
		x, y = r-y, x
	}
	return t.Image.At(b.Min.X+x, b.Min.Y+y)
}

func upright(img image.Image, how int) image.Image {
	if how == 1 {
		return img
	}
	return turned{img, how}
}

// reduce makes a picture smaller so that its longer side is at most this long.
func reduce(img image.Image, longest int) image.Image {
	b := img.Bounds()
	if b.Dx() <= longest && b.Dy() <= longest {
		return img
	}
	w, h := fit(b, longest, longest)
	return scaled(img, w, h, image.Rect(0, 0, w, h), draw.BiLinear)
}

func fit(b image.Rectangle, width, height int) (w, h int) {
	w, h = width, max(b.Dy()*width/b.Dx(), 1)
	if h > height {
		w, h = max(b.Dx()*height/b.Dy(), 1), height
	}
	return
}

// scaled returns a part of the picture as it is when the whole is w by h.
func scaled(img image.Image, w, h int, part image.Rectangle, by draw.Scaler) *image.RGBA {
	out := image.NewRGBA(part)
	draw.Draw(out, part, image.White, image.Point{}, draw.Src) // behind see-through stickers
	by.Scale(out, image.Rect(0, 0, w, h), img, img.Bounds(), draw.Over, nil)
	return out
}

// forPebble fits a picture into a box and gives it the watch's colours.
func forPebble(img image.Image, width, height int, look *tone, mono bool) *WatchPicture {
	w, h := fit(img.Bounds(), width, height)
	return partForPebble(img, w, h, image.Rect(0, 0, w, h), look, mono)
}

func partForPebble(img image.Image, width, height int, part image.Rectangle, look *tone, mono bool) *WatchPicture {
	px := look.apply(scaled(img, width, height, part, draw.CatmullRom))
	w, h := part.Dx(), part.Dy()
	out := &WatchPicture{W: w, H: h}
	if mono {
		row := (w + 7) / 8
		data := make([]byte, row*h)
		for i, c := range dither(px, w, []rgb{{0, 0, 0}, {255, 255, 255}}) {
			if c == 1 {
				data[i/w*row+i%w/8] |= 1 << (i % w % 8) // the lowest bit is the leftmost
			}
		}
		out.Data = base64.StdEncoding.EncodeToString(data)
		return out
	}
	row := (w + 1) / 2
	data := make([]byte, 16+row*h)
	for i, c := range look.palette {
		data[i] = 0xc0 | byte(c[0]/85)<<4 | byte(c[1]/85)<<2 | byte(c[2]/85)
	}
	for i, c := range dither(px, w, look.palette) {
		data[16+i/w*row+i%w/2] |= byte(c) << (4 * (1 - i%w%2)) // the left one is in the upper half
	}
	out.Data = base64.StdEncoding.EncodeToString(data)
	return out
}

type rgb [3]float32

// tone is what a photo needs to look good on the watch: its darkest and lightest part, and its colours.
type tone struct {
	low, high float32
	palette   []rgb
}

// toneOf uses the whole range from black to white, as the displays have little contrast.
func toneOf(img image.Image) *tone {
	w, h := fit(img.Bounds(), 160, 160)
	small := scaled(img, w, h, image.Rect(0, 0, w, h), draw.ApproxBiLinear)
	t := &tone{0, 255, nil}
	px := t.apply(small)
	light := make([]float64, len(px))
	for i, p := range px {
		light[i] = float64(0.3*p[0] + 0.59*p[1] + 0.11*p[2])
	}
	sort.Float64s(light)
	low, high := float32(light[len(px)/50]), float32(light[len(px)-1-len(px)/50])
	if high-low >= 60 { // otherwise nearly one colour: leave it alone
		t.low, t.high = low, high
		px = t.apply(small)
	}
	t.palette = bestColours(px, w)
	return t
}

func (t *tone) apply(img *image.RGBA) []rgb {
	px := make([]rgb, len(img.Pix)/4)
	for i := range px {
		for c := range px[i] {
			px[i][c] = min(max((float32(img.Pix[4*i+c])-t.low)*255/(t.high-t.low), 0), 255)
		}
	}
	return px
}

// bestColours picks the 16 of the watch's 64 colours that a picture needs most. 16 take half the memory.
func bestColours(px []rgb, w int) []rgb {
	all := make([]rgb, 64)
	for i := range all {
		all[i] = rgb{float32(i >> 4 * 85), float32(i >> 2 & 3 * 85), float32(i & 3 * 85)}
	}
	count := make([]int, 64)
	for _, c := range dither(px, w, all) {
		count[c]++
	}
	count[0], count[63] = len(px)+1, len(px)+1 // always black and white
	order := make([]int, 64)
	for i := range order {
		order[i] = i
	}
	sort.SliceStable(order, func(i, j int) bool { return count[order[i]] > count[order[j]] })
	out := make([]rgb, 16)
	for i := range out {
		out[i] = all[order[i]]
	}
	return out
}

// dither replaces every pixel by the number of the closest colour and spreads the error to its
// neighbours (Floyd–Steinberg), row by row in alternating directions.
func dither(px []rgb, w int, palette []rgb) []int {
	out := make([]int, len(px))
	here, next := make([]rgb, w+2), make([]rgb, w+2)
	for y := range len(px) / w {
		step, x := 1, 0
		if y%2 == 1 {
			step, x = -1, w-1
		}
		for range w {
			i := y*w + x
			var want rgb
			for c := range want {
				want[c] = min(max(px[i][c]+here[x+1][c], -40), 295)
			}
			best := float32(1e12)
			for n, p := range palette {
				r, g, b := want[0]-p[0], want[1]-p[1], want[2]-p[2]
				if d := 3*r*r + 6*g*g + 2*b*b; d < best {
					best, out[i] = d, n
				}
			}
			for c := range want {
				e := want[c] - palette[out[i]][c]
				here[x+1+step][c] += e * 7 / 16
				next[x+1-step][c] += e * 3 / 16
				next[x+1][c] += e * 5 / 16
				next[x+1+step][c] += e * 1 / 16
			}
			x += step
		}
		here, next = next, here
		clear(next)
	}
	return out
}
