# The local map

The map is cut into pieces, one degree of latitude by one of longitude, named
for their south-west corner: `N44W122.map` covers 44 to 45 north and 122 to
121 west. A station fetches the pieces within about 75 miles of it, once, when
its owner presses "Get the map", and keeps them in the `maps` folder of its
data. After that it needs no internet. A piece is about half a megabyte.

The pieces are looked for at `Site` in `maps.go`:
`https://github.com/ke7add/meshmail/releases/download/maps-1/`. A piece that
is not there only means that the map stays plain in that square.

**The maps-1 release must never be marked as the latest one.** Stations look
for new versions at `releases/latest`. Tick "Set as a pre-release" for it.

## Format

A piece is a zip with two files.

- `relief.jpg`: the hills, 1720 dots wide, on the Mercator projection.
- `lines.json`: `v` (1), `lat` and `lon` of the south-west corner, `width`
  (1720) and `height` of the square in dots, the paths `water` (filled),
  `rivers`, `minor`, `mid` and `major` (roads) with only the letters M, L and
  z, `shields` (road number, x, y) and `towns` (name, x, y, size 0 to 3).
  Places are in dots from the north-west corner.

A file of several pieces, as "Save the map to a file" makes, is a zip of them.
The program checks every piece before keeping it.

## Making pieces

Python 3 with pyarrow, numpy, pillow and shapely 2, and about a minute for
the north-west corner of the United States:

    python3 maps/make/fetch.py -125 41 -111 49 data
    python3 maps/make/cut.py -125 41 -111 49 data pieces

West, south, east and north are whole degrees.

## Where it comes from

- Roads, water and towns: [Overture Maps](https://docs.overturemaps.org/attribution/),
  most of it © OpenStreetMap contributors, under the
  [Open Database License](https://opendatacommons.org/licenses/odbl/). The
  pieces are under that licence too, not the program's.
- Hills: [Terrain Tiles](https://registry.opendata.aws/terrain-tiles/) by
  Mapzen, from USGS and other open data
  ([full list](https://github.com/tilezen/joerd/blob/master/docs/attribution.md)).

The screens show this credit under the map. Leave it there.
