package core

import (
	"crypto/ed25519"
	"math/rand"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// The shared copy gives every addressee the message that was signed for it, and
// one that is damaged gives none that looks genuine and stops nothing.
func TestGroupForm(t *testing.T) {
	n := ackNode("KA1AAA")
	to := []Addr{MustAddr("KB1BBB"), MustAddr("KC1CCC-7"), MustAddr("KD1DDD")}
	its, err := n.ComposeGroup(to, "Übung", "The net meets at seven. "+strings.Repeat("Bring water. ", 30))
	if err != nil {
		t.Fatal(err)
	}
	out, err := n.ComposeOutsideGroup(to[0], []string{"W7XYZ-7", "W7ABC"}, "At the lake")
	if err != nil {
		t.Fatal(err)
	}
	rng := rand.New(rand.NewSource(1))
	for _, its := range [][]*Item{its, its[1:], out} {
		blob := append([]byte{1}, append(slices.Clone(to[2][:]), groupForm(its)...)...)
		trail, ms, err := openGroup(its[0].Group.ID, blob)
		if err != nil || len(trail) != 1 || trail[0] != to[2] || len(ms) != len(its) {
			t.Fatal(err, trail, len(ms))
		}
		for _, it := range its {
			m := ms[it.Group.I]
			if !reflect.DeepEqual(m, it.Mail) || !ed25519.Verify(m.Key, m.content(), m.Sig) {
				t.Errorf("went in as %+v and came out as %+v", it.Mail, m)
			}
		}
		t.Logf("%d bytes for %d, of which one alone has %d", len(blob), len(its), len(its[0].Mail.Encode()))
		for k := range blob {
			openGroup(its[0].Group.ID, blob[:k])
		}
		for range 600 {
			b := slices.Clone(blob)
			b[rng.Intn(len(b))] ^= byte(1 + rng.Intn(255))
			_, ms, err := openGroup(its[0].Group.ID, b)
			if err != nil {
				continue
			}
			for i, m := range ms {
				if k := slices.IndexFunc(its, func(it *Item) bool { return it.Group.I == i }); ed25519.Verify(m.Key, m.content(), m.Sig) && (k < 0 || m.Body != its[k].Mail.Body || m.To != its[k].Mail.To) {
					t.Fatal("a damaged copy gave a message that is signed")
				}
			}
		}
	}
}

// Whatever comes in as type 16, nothing falls over.
func TestGroupNoise(t *testing.T) {
	n, rng := ackNode("KA1AAA"), rand.New(rand.NewSource(2))
	its, _ := n.ComposeGroup([]Addr{MustAddr("KB1BBB"), MustAddr("KC1CCC")}, "", "Hello")
	for range 20000 {
		b := make([]byte, rng.Intn(60))
		rng.Read(b)
		if len(b) > 0 {
			b[0] = byte(rng.Intn(4))
		}
		if len(b) > 12 && rng.Intn(2) == 0 {
			copy(b[1:], its[0].Group.ID[:])
			b[9], b[10], b[11] = byte(rng.Intn(3)), byte(rng.Intn(3)), byte(rng.Intn(3))
		}
		f := &Frame{Type: TGroup, Hops: 1, Prev: MustAddr("KB1BBB"), Src: MustAddr("KB1BBB"), Next: []Addr{Everyone, n.Cfg.Call}[rng.Intn(2)], ID: rng.Uint32(), Payload: b}
		f.Dst = f.Next
		n.onGroup(n.ports[0], f)
	}
	for _, it := range its {
		if it.Status == Delivered {
			t.Error("noise delivered a message")
		}
	}
}

// A station that was given nothing cannot make another let go of a message by
// saying that it keeps it.
func TestGroupHeldByStranger(t *testing.T) {
	n := ackNode("KA1AAA")
	its, err := n.ComposeGroup([]Addr{MustAddr("KB1BBB"), MustAddr("KC1CCC")}, "", "Hello")
	if err != nil {
		t.Fatal(err)
	}
	its[1].Box = Held
	b := append([]byte{groupAnswer}, its[0].Group.ID[:]...)
	b = append(b, stAccepted, 0, 0, 0, 0, 3)
	who := MustAddr("KD1DDD")
	n.onGroup(n.ports[0], &Frame{Type: TGroup, Hops: 1, Prev: who, Src: who, Next: n.Cfg.Call, Dst: n.Cfg.Call, ID: 7, Payload: b})
	if its[0].Status == AtMailbox || n.Store.Items[its[1].Mail.ID] == nil {
		t.Error("a stranger's word was taken")
	}
}
