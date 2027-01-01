# The local map

The map is cut into pieces, one degree of latitude by one of longitude, named
for their south-west corner: `N44W122.map` covers 44 to 45 north and 122 to
121 west. When its owner presses "Get the map", a station makes the pieces
within about 75 miles of it and keeps them in the `maps` folder of its data.
After that it needs no internet. A piece is about a third of a megabyte.

`make.go` makes a piece from two free services, anywhere in the world:

- [OpenFreeMap](https://openfreemap.org) for roads, water and towns: vector
  tiles in the [OpenMapTiles](https://openmaptiles.org/schema/) layout, zoom 11.
- [Terrain Tiles](https://registry.opendata.aws/terrain-tiles/) on Amazon's open
  data store for the hills, zoom 10.

OpenFreeMap's [terms](https://openfreemap.org/tos/) allow an area for offline
use when the user starts each download, it is at most 3,000 tiles and 50 MB,
there are at most 4 requests at a time, and the User-Agent names the program.
`make.go` keeps to all of these; do not loosen them. Central Oregon takes about
14 MB, and New York about 22 MB, hills included.

## If OpenFreeMap goes away

It is a free service that may stop without notice. When it does not answer, a
station looks for ready-made pieces at `Site` in `maps.go`:
`https://github.com/ke7add/meshmail/releases/download/maps-1/skyhop73-map.zip`.
**That file is not there, and is not needed while OpenFreeMap works.** To put it
there, zip the pieces, stored and not compressed
(`zip -0 skyhop73-map.zip LICENSE.txt *.map`). Stations read the list at its end
and then only the pieces they need. **The maps-1 release must never be marked as
the latest one,** since stations look for new versions at `releases/latest`: tick
"Set as a pre-release" for it, and put the credits in its text.

## Format

A piece is a zip with three files.

- `relief.jpg`: the hills, 1720 dots wide, on the Mercator projection.
- `lines.json`: `v` (1), `lat` and `lon` of the south-west corner, `width`
  (1720) and `height` of the square in dots, the paths `water` (filled),
  `rivers`, `minor`, `mid` and `major` (roads) with only the letters M, L and
  z, `shields` (road number, x, y) and `towns` (name, x, y, size 0 to 3).
  Places are in dots from the north-west corner.
- `LICENSE.txt`: the licence and credits, the same text as the file here.

A file of several pieces, as "Save the map to a file" makes, is a zip of them.
The program checks every piece before keeping it.

## Making ready-made pieces

Python 3 with pyarrow, numpy, pillow and shapely 2, and about a minute for
the north-west corner of the United States:

    python3 maps/make/fetch.py -125 41 -111 49 data
    python3 maps/make/cut.py -125 41 -111 49 data pieces

West, south, east and north are whole degrees.

Before making pieces for a new region, look at the `sources` column of the
Overture data, compare it with
[Overture's list](https://docs.overturemaps.org/attribution/), and add what is
missing to `LICENSE.txt`. In the north-west pieces everything is from
OpenStreetMap except 118 of 305,496 road parts, from TomTom under the same
licence.

## Licence and credits

`LICENSE.txt` has them, for both ways of making pieces. The pieces are under the
[Open Database License](https://opendatacommons.org/licenses/odbl/1-0/), not the
program's licence. Keep the credit on the screen under the map and `LICENSE.txt`
in every piece. The hills have
[credits of their own](https://github.com/tilezen/joerd/blob/master/docs/attribution.md)
for each country.
