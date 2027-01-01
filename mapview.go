package main

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"

	"meshmail/maps"
)

// mapView is the local map as the Dashboard and Positions screens need it.
type mapView struct {
	maps.View
	Here bool    `json:"here"` // this station's place is known
	Lat  float64 `json:"lat"`
	Lon  float64 `json:"lon"`
}

// here is this station's place: from its GPS, or what its owner entered,
// whether shared or not, or else its place in the practice region.
func (a *App) here(lat, lon float64) mapView {
	if p := a.set.APRS; p.Lat != 0 || p.Lon != 0 {
		lat, lon = p.Lat, p.Lon
	}
	if a.gps != nil {
		if f, ok := a.gps.Fix(); ok {
			lat, lon = f.Lat, f.Lon
		}
	}
	v := mapView{Lat: lat, Lon: lon, Here: lat != 0 || lon != 0}
	v.View = a.maps.View(lat, lon, v.Here)
	return v
}

func (a *App) mapRoutes(m *http.ServeMux, post func(string, func([]byte) (any, error))) {
	post("/api/map", func(b []byte) (any, error) {
		var q struct {
			Action   string
			Lat, Lon *float64
		}
		if json.Unmarshal(b, &q) != nil {
			return nil, errors.New("That could not be read.")
		}
		switch q.Action {
		case "fetch":
			if q.Lat != nil && q.Lon != nil {
				return nil, a.maps.Fetch(*q.Lat, *q.Lon)
			}
			v := a.State("").Map
			if !v.Here {
				return nil, errors.New("Enter this station's latitude and longitude on the Positions screen first. You do not have to share them.")
			}
			return nil, a.maps.Fetch(v.Lat, v.Lon)
		case "clear":
			return nil, a.maps.Clear()
		}
		return nil, errors.New("Unknown action.")
	})
	m.HandleFunc("GET /api/map/{name}/{file}", func(w http.ResponseWriter, r *http.Request) {
		b, err := a.maps.Part(r.PathValue("name"), r.PathValue("file"))
		if err != nil {
			reply(w, nil, err)
			return
		}
		kind := "application/json"
		if r.PathValue("file") == "relief.jpg" {
			kind = "image/jpeg"
		}
		w.Header().Set("Content-Type", kind)
		// The page asks with the piece's time, so a newer one has a new address.
		w.Header().Set("Cache-Control", "private, max-age=2592000")
		w.Write(b)
	})
	m.HandleFunc("GET /api/map/LICENSE.txt", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Write(maps.License)
	})
	m.HandleFunc("GET /api/map/skyhop73-map.zip", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/zip")
		w.Header().Set("Content-Disposition", `attachment; filename="skyhop73-map.zip"`)
		a.maps.Save(w)
	})
	m.HandleFunc("POST /api/map/file", func(w http.ResponseWriter, r *http.Request) {
		reply(w, nil, a.mapFile(http.MaxBytesReader(w, r.Body, maps.MostFile)))
	})
}

func (a *App) mapFile(r io.Reader) error {
	f, err := os.CreateTemp("", "skyhop73-map-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	defer f.Close()
	n, err := io.Copy(f, r)
	if err != nil {
		return errors.New("The file did not arrive whole, or is too large.")
	}
	_, err = a.maps.Load(f, n)
	return err
}
