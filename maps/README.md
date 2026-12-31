# The local map

The map is cut into pieces, one degree of latitude by one of longitude, named
for their south-west corner: `N44W122.map` covers 44 to 45 north and 122 to
121 west. A station fetches the pieces within about 75 miles of it, once, when
its owner presses "Get the map", and keeps them in the `maps` folder of its
data. After that it needs no internet. A piece is about half a megabyte.

The pieces are all in one file, `skyhop73-map.zip`, in the maps-1 release of
this repository (`Site` in `maps.go`). A station does not download the file: it
reads the list at its end and then only the pieces it needs. A piece that is not
there only means that the map stays plain in that square.

To add regions, put the new pieces and the old ones into one zip, stored and not
compressed (`zip -0 skyhop73-map.zip LICENSE.txt *.map`), and replace the file in
that release. Stations find it at the same address.

**The maps-1 release must never be marked as the latest one.** Stations look
for new versions at `releases/latest`. Tick "Set as a pre-release" for it.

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

## Making pieces

Python 3 with pyarrow, numpy, pillow and shapely 2, and about a minute for
the north-west corner of the United States:

    python3 maps/make/fetch.py -125 41 -111 49 data
    python3 maps/make/cut.py -125 41 -111 49 data pieces

West, south, east and north are whole degrees.

## Where it comes from

`LICENSE.txt` has the licence and the credits. The pieces are under the
[Open Database License](https://opendatacommons.org/licenses/odbl/1-0/), not
the program's licence. Keep the credit on the screen under the map, in every
piece, and in the text of the maps release.

- Roads, water and towns: © OpenStreetMap contributors,
  [Overture Maps Foundation](https://docs.overturemaps.org/attribution/). In
  the north-west pieces everything is from OpenStreetMap except 118 of 305,496
  road parts, which are from TomTom, also under the Open Database License.
- Hills: [Terrain Tiles](https://registry.opendata.aws/terrain-tiles/), first
  made by Mapzen. United States 3DEP (formerly NED) and global GMTED2010 and
  SRTM terrain data courtesy of the U.S. Geological Survey. Canada terrain data
  contains information licensed under the
  [Open Government Licence – Canada](https://open.canada.ca/en/open-government-licence-canada).
  Global ETOPO1 terrain data: U.S. National Oceanic and Atmospheric
  Administration.

Other regions can have other sources, with credits of their own. Before making
pieces for one, look at the `sources` column of the Overture data and the
`x-amz-meta-x-imagery-sources` header of the terrain tiles, compare them with
[Overture's list](https://docs.overturemaps.org/attribution/) and
[the terrain list](https://github.com/tilezen/joerd/blob/master/docs/attribution.md),
and add what is missing to `LICENSE.txt` and the screen.
