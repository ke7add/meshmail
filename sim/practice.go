package sim

import "meshmail/core"

const (
	Local = "2 m"
	Trunk = "440 MHz"
)

type Sample struct {
	Call string
	Role core.Role
	X, Y float64
	Off  bool // starts switched off
	Note string
}

// Practice is the made-up region. No real callsign starts with Q.
var Practice = []Sample{
	{"QB1WST", core.Backbone, 0, 0, false, "West mountain top"},
	{"QB2MID", core.Backbone, 60, 10, false, "Middle mountain top"},
	{"QB3EST", core.Backbone, 120, 0, false, "East mountain top"},
	{"QB4STH", core.Backbone, 60, -30, false, "South mountain top, the way round if the middle one fails"},
	{"QR1VAL", core.Area, -20, 15, false, "West valley cloud and mailbox"},
	{"QR2RIV", core.Area, 60, 45, false, "River cloud and mailbox"},
	{"QR3BAY", core.Area, 140, 20, false, "Bay cloud and mailbox"},
	{"QK7SAM", core.Client, -12, 22, true, "Neighbor in the west valley, starts switched off"},
	{"QK7ANN", core.Client, -25, 16, false, "Friend in the west valley, likes to chat"},
	{"QK7JOE", core.Client, 62, 52, false, "Friend on the river"},
	{"QK7PAL", core.Client, 146, 26, false, "Friend by the bay, answers every message"},
}

type Place struct {
	Name string
	X, Y float64
}

// Places are where a real person's station can stand on the practice map.
var Places = []Place{
	{"West valley", -28, 20},
	{"River", 55, 52},
	{"Bay", 136, 28},
	{"West valley, second station", -24, 6},
}
