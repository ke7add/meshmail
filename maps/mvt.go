package maps

import (
	"encoding/binary"
	"errors"
	"math"
	"strconv"
)

// The part of the Mapbox vector tile format that the map needs. A tile is
// protocol buffers: layers of features with tags and a drawing in whole steps.

type feature struct {
	kind  int // 1 points, 2 lines, 3 areas
	tags  map[string]string
	parts [][]point
}

type point struct{ x, y float64 }

type layer struct {
	extent   float64
	features []feature
}

var errTile = errors.New("not a map tile")

// fields walks one protocol buffer message.
func fields(b []byte, each func(n int, v uint64, b []byte) error) error {
	for len(b) > 0 {
		key, k := binary.Uvarint(b)
		if k <= 0 {
			return errTile
		}
		b = b[k:]
		var v uint64
		var c []byte
		switch key & 7 {
		case 0:
			if v, k = binary.Uvarint(b); k <= 0 {
				return errTile
			}
			b = b[k:]
		case 1, 5:
			k = 8
			if key&7 == 5 {
				k = 4
			}
			if len(b) < k {
				return errTile
			}
			c, b = b[:k], b[k:]
		case 2:
			if v, k = binary.Uvarint(b); k <= 0 || v > uint64(len(b)-k) {
				return errTile
			}
			c, b = b[k:k+int(v)], b[k+int(v):]
		default:
			return errTile
		}
		if err := each(int(key>>3), v, c); err != nil {
			return err
		}
	}
	return nil
}

func numbers(b []byte) ([]uint64, error) {
	var out []uint64
	for len(b) > 0 {
		v, k := binary.Uvarint(b)
		if k <= 0 {
			return nil, errTile
		}
		out, b = append(out, v), b[k:]
	}
	return out, nil
}

// tile reads the layers that want names. Of the tags it
// keeps words and whole numbers.
func tile(b []byte, want map[string]bool) (map[string]layer, error) {
	out := map[string]layer{}
	err := fields(b, func(n int, _ uint64, b []byte) error {
		if n != 3 {
			return nil
		}
		var name string
		var raw [][]byte
		var keys, vals []string
		l := layer{extent: 4096}
		err := fields(b, func(n int, v uint64, b []byte) error {
			switch n {
			case 1:
				name = string(b)
			case 2:
				raw = append(raw, b)
			case 3:
				keys = append(keys, string(b))
			case 4:
				word := ""
				if err := fields(b, func(n int, v uint64, b []byte) error {
					if n == 1 {
						word = string(b)
					} else if n == 4 || n == 5 {
						word = strconv.FormatUint(v, 10)
					}
					return nil
				}); err != nil {
					return err
				}
				vals = append(vals, word)
			case 5:
				l.extent = float64(v)
			}
			return nil
		})
		if err != nil {
			return err
		}
		if !want[name] {
			return nil
		}
		if l.extent < 1 || l.extent > 1<<16 {
			return errTile
		}
		for _, r := range raw {
			f, err := readFeature(r, keys, vals)
			if err != nil {
				return err
			}
			l.features = append(l.features, f)
		}
		out[name] = l
		return nil
	})
	return out, err
}

func readFeature(b []byte, keys, vals []string) (feature, error) {
	f := feature{tags: map[string]string{}}
	err := fields(b, func(n int, v uint64, b []byte) error {
		switch n {
		case 2:
			t, err := numbers(b)
			if err != nil || len(t)%2 != 0 {
				return errTile
			}
			for i := 0; i < len(t); i += 2 {
				if t[i] >= uint64(len(keys)) || t[i+1] >= uint64(len(vals)) {
					return errTile
				}
				f.tags[keys[t[i]]] = vals[t[i+1]]
			}
		case 3:
			f.kind = int(v)
		case 4:
			g, err := numbers(b)
			if err != nil {
				return err
			}
			f.parts, err = drawing(g)
			return err
		}
		return nil
	})
	return f, err
}

func drawing(g []uint64) ([][]point, error) {
	var out [][]point
	var x, y int64
	for i := 0; i < len(g); {
		do, n := g[i]&7, int(g[i]>>3)
		i++
		switch do {
		case 1, 2:
			if n > (len(g)-i)/2 {
				return nil, errTile
			}
			for ; n > 0; n-- {
				x += int64(g[i]>>1) ^ -int64(g[i]&1)
				y += int64(g[i+1]>>1) ^ -int64(g[i+1]&1)
				i += 2
				if x < math.MinInt32 || x > math.MaxInt32 || y < math.MinInt32 || y > math.MaxInt32 {
					return nil, errTile
				}
				if do == 1 {
					out = append(out, nil)
				} else if len(out) == 0 {
					return nil, errTile
				}
				k := len(out) - 1
				out[k] = append(out[k], point{float64(x), float64(y)})
			}
		case 7: // back to where the ring began
		default:
			return nil, errTile
		}
	}
	return out, nil
}
