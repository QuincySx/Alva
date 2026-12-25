package desktopapi

import (
	"bytes"
	"encoding/binary"
	"errors"
	"image"
	"image/draw"
	"io"
	"math"
	"reflect"
	"slices"
	"time"

	"github.com/QuincySx/Alva/apps/hub/product"
)

// Local IPC is positional and same-build only. Unlike JSON tags and gob
// zero-elision it preserves optional false/zero, empty slices and private
// paging state. No type names from the wire are ever instantiated.
const maxPacket = 128 << 20

var errPacket = errors.New("invalid desktop IPC packet")
var clockType = reflect.TypeFor[time.Time]()
var pictureType = reflect.TypeFor[image.Image]()

// Skill metadata is a closed union of data values, never executable types.
var metadataKinds = []reflect.Type{
	reflect.TypeFor[string](), reflect.TypeFor[bool](), reflect.TypeFor[int](), reflect.TypeFor[int64](), reflect.TypeFor[uint64](), reflect.TypeFor[float64](), clockType, reflect.TypeFor[[]any](), reflect.TypeFor[map[string]any](),
}

type codec struct {
	buf    bytes.Buffer
	read   bool
	err    error
	budget int
}

func packet(data []byte) *codec {
	c := &codec{read: data != nil, budget: maxPacket * 2}
	if data != nil {
		c.buf = *bytes.NewBuffer(data)
	}
	return c
}
func (c *codec) number(n uint64) uint64 {
	if c.err != nil {
		return 0
	}
	if c.read {
		v, e := binary.ReadUvarint(&c.buf)
		c.err = e
		return v
	}
	var b [10]byte
	c.buf.Write(b[:binary.PutUvarint(b[:], n)])
	return n
}
func (c *codec) raw(data []byte) []byte {
	n := c.number(uint64(len(data)))
	if c.read {
		if n > uint64(c.buf.Len()) {
			c.err = errPacket
			return nil
		}
		return c.buf.Next(int(n))
	}
	if n > maxPacket {
		c.err = errPacket
		return nil
	}
	c.buf.Write(data)
	return data
}
func (c *codec) field(pointer any) { c.walk(reflect.ValueOf(pointer).Elem(), 0) }
func (c *codec) walk(v reflect.Value, depth int) {
	if c.err != nil {
		return
	}
	if depth > 96 || c.buf.Len() > maxPacket || c.budget < 0 {
		c.err = errPacket
		return
	}
	if !v.CanAddr() {
		tmp := reflect.New(v.Type()).Elem()
		tmp.Set(v)
		v = tmp
	}
	// Only the Hub can receive on Done. Desktop observes progress via the
	// transcript and the execution ID, never by consuming the owner's result.
	if v.Type() == reflect.TypeFor[product.TurnStart]() {
		r := v.Addr().Interface().(*product.TurnStart)
		c.field(&r.TurnID)
		c.field(&r.ExecutionID)
		return
	}
	if v.Type() == clockType {
		if c.read {
			b := c.raw(nil)
			if c.err == nil {
				c.err = v.Addr().Interface().(*time.Time).UnmarshalBinary(b)
			}
		} else {
			b, e := v.Interface().(time.Time).MarshalBinary()
			c.err = e
			c.raw(b)
		}
		return
	}
	switch v.Kind() {
	case reflect.Bool:
		var b uint64
		if v.Bool() {
			b = 1
		}
		b = c.number(b)
		if b > 1 {
			c.err = errPacket
		}
		if c.read {
			v.SetBool(b == 1)
		}
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		x := v.Int()
		u := c.number(uint64(x<<1) ^ uint64(x>>63))
		if c.read {
			x = int64(u>>1) ^ -int64(u&1)
			if v.OverflowInt(x) {
				c.err = errPacket
			}
			v.SetInt(x)
		}
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		n := c.number(v.Uint())
		if c.read {
			if v.OverflowUint(n) {
				c.err = errPacket
			}
			v.SetUint(n)
		}
	case reflect.Float32, reflect.Float64:
		n := c.number(math.Float64bits(v.Float()))
		if c.read {
			v.SetFloat(math.Float64frombits(n))
		}
	case reflect.String:
		if c.read {
			v.SetString(string(c.raw(nil)))
		} else {
			c.raw([]byte(v.String()))
		}
	case reflect.Pointer, reflect.Interface:
		present := !v.IsNil()
		c.field(&present)
		if !present || c.err != nil {
			return
		}
		if v.Type() == reflect.TypeFor[any]() {
			if c.read {
				i := c.number(0)
				if i >= uint64(len(metadataKinds)) {
					c.err = errPacket
					return
				}
				cost := max(1, int(metadataKinds[i].Size()))
				if cost > c.budget {
					c.err = errPacket
					return
				}
				c.budget -= cost
				inner := reflect.New(metadataKinds[i]).Elem()
				c.walk(inner, depth+1)
				v.Set(inner)
			} else {
				inner := v.Elem()
				i := slices.Index(metadataKinds, inner.Type())
				if i < 0 {
					c.err = errPacket
					return
				}
				c.number(uint64(i))
				c.walk(inner, depth+1)
			}
			return
		}
		if v.Type() == pictureType {
			var img image.NRGBA
			if !c.read {
				src := v.Interface().(image.Image)
				if n, ok := src.(*image.NRGBA); ok && n.Stride == 4*n.Rect.Dx() && len(n.Pix) == n.Stride*n.Rect.Dy() {
					img = *n
				} else {
					img = *image.NewNRGBA(src.Bounds())
					draw.Draw(&img, img.Rect, src, img.Rect.Min, draw.Src)
				}
			}
			c.walk(reflect.ValueOf(&img).Elem(), depth+1)
			if c.read {
				v.Set(reflect.ValueOf(&img))
			}
			return
		}
		if v.Kind() != reflect.Pointer {
			c.err = errPacket
			return
		}
		if c.read {
			size := max(1, int(v.Type().Elem().Size()))
			if size > c.budget {
				c.err = errPacket
				return
			}
			c.budget -= size
			v.Set(reflect.New(v.Type().Elem()))
		}
		c.walk(v.Elem(), depth+1)
	case reflect.Struct:
		hidden := false
		for i := 0; i < v.NumField() && c.err == nil; i++ {
			if !v.Field(i).CanInterface() {
				hidden = true
				continue
			}
			c.walk(v.Field(i), depth+1)
		}
		if hidden {
			for _, ptr := range product.DesktopFields(v.Addr().Interface()) {
				c.walk(reflect.ValueOf(ptr).Elem(), depth+1)
			}
		}
	case reflect.Array:
		for i := 0; i < v.Len() && c.err == nil; i++ {
			c.walk(v.Index(i), depth+1)
		}
	case reflect.Slice, reflect.Map:
		var count uint64
		if !v.IsNil() {
			count = uint64(v.Len()) + 1
		}
		count = c.number(count)
		if count == 0 {
			return
		}
		if count > maxPacket+1 {
			c.err = errPacket
			return
		}
		n := int(count - 1)
		if v.Kind() == reflect.Slice && v.Type().Elem().Kind() == reflect.Uint8 {
			if c.read {
				if n > c.buf.Len() {
					c.err = errPacket
					return
				}
				v.SetBytes(c.buf.Next(n)[:n:n])
			} else {
				c.buf.Write(v.Bytes())
			}
			return
		}
		if c.read {
			size := int(v.Type().Elem().Size()) + 1
			if v.Kind() == reflect.Map {
				size += int(v.Type().Key().Size()) + 48
			}
			if n > c.budget/size || n > c.buf.Len() || (v.Type().Elem().Size() == 0 && n > 1<<20) {
				c.err = errPacket
				return
			}
			c.budget -= n * size
		}
		if v.Kind() == reflect.Slice {
			if c.read {
				v.Set(reflect.MakeSlice(v.Type(), n, n))
			}
			for i := 0; i < n && c.err == nil; i++ {
				c.walk(v.Index(i), depth+1)
			}
		} else if c.read {
			v.Set(reflect.MakeMapWithSize(v.Type(), n))
			for i := 0; i < n && c.err == nil; i++ {
				k := reflect.New(v.Type().Key()).Elem()
				x := reflect.New(v.Type().Elem()).Elem()
				c.walk(k, depth+1)
				c.walk(x, depth+1)
				v.SetMapIndex(k, x)
			}
		} else {
			it := v.MapRange()
			for it.Next() && c.err == nil {
				c.walk(it.Key(), depth+1)
				c.walk(it.Value(), depth+1)
			}
		}
	default:
		c.err = errPacket
	}
}
func (c *codec) done() error {
	if c.err != nil {
		return c.err
	}
	if c.read && c.buf.Len() != 0 {
		return errPacket
	}
	return nil
}
func (c *codec) send(w io.Writer) error {
	if c.err != nil {
		return c.err
	}
	if c.buf.Len() > maxPacket {
		return errPacket
	}
	var h [4]byte
	binary.LittleEndian.PutUint32(h[:], uint32(c.buf.Len()))
	if _, err := w.Write(h[:]); err != nil {
		return err
	}
	_, err := c.buf.WriteTo(w)
	return err
}
func receive(r io.Reader) (*codec, error) {
	var h [4]byte
	if _, e := io.ReadFull(r, h[:]); e != nil {
		return nil, e
	}
	n := binary.LittleEndian.Uint32(h[:])
	if n > maxPacket {
		return nil, errPacket
	}
	b := make([]byte, n)
	if _, e := io.ReadFull(r, b); e != nil {
		return nil, e
	}
	return packet(b), nil
}
