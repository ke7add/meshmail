# Cuts map pieces, one degree each way, from what fetch.py brought:
#   cut.py WEST SOUTH EAST NORTH DATADIR OUTDIR
# The terrain comes from the open Terrain Tiles on AWS. README.md has the format.
import http.client, sys, os, io, math, json, zipfile, collections, multiprocessing as mp, urllib.request, urllib.error
from concurrent.futures import ThreadPoolExecutor
import numpy as np, pyarrow.parquet as pq, pyarrow.compute as pc
from PIL import Image
import shapely
from shapely import wkb
from shapely.geometry import box, LineString, MultiLineString
from shapely.ops import linemerge

K = 1720          # picture dots to a degree of longitude
Z = 11            # zoom of the terrain tiles
TILES = 'https://s3.amazonaws.com/elevation-tiles-prod/terrarium'
merc = lambda la: math.degrees(math.asinh(math.tan(math.radians(la))))
n = 2 ** Z
LICENSE = open(os.path.join(os.path.dirname(os.path.abspath(__file__)), '..', 'LICENSE.txt'), 'rb').read()  # README.md says what to check for a new region
tx = lambda lo: (lo + 180) / 360 * n * 256
ty = lambda la: (180 - merc(la)) / 360 * n * 256

def tile(p):
    for k in range(4):
        try:
            a = np.asarray(Image.open(io.BytesIO(urllib.request.urlopen(f'{TILES}/{Z}/{p[0]}/{p[1]}.png', timeout=30).read())).convert('RGB')).astype('f4')
            return p, a[..., 0] * 256 + a[..., 1] + a[..., 2] / 256 - 32768
        except urllib.error.HTTPError as e:
            if e.code == 404: return p, np.zeros((256, 256), 'f4')
        except (OSError, http.client.HTTPException): pass
    raise SystemExit(f'terrain tile {p} would not come')

def relief(lat, lon, h):
    pad = 4  # tile dots beyond each edge, so that neighbouring pieces shade alike
    l, r, t, b = tx(lon) - pad, tx(lon + 1) + pad, ty(lat + 1) - pad, ty(lat) + pad
    x0, x1, y0, y1 = int(l // 256), int(r // 256), int(t // 256), int(b // 256)
    E = np.zeros(((y1 - y0 + 1) * 256, (x1 - x0 + 1) * 256), 'f4')
    with ThreadPoolExecutor(12) as ex:
        for (x, y), a in ex.map(tile, [(x, y) for x in range(x0, x1 + 1) for y in range(y0, y1 + 1)]):
            E[(y - y0) * 256:(y - y0 + 1) * 256, (x - x0) * 256:(x - x0 + 1) * 256] = a
    s = K / (tx(1) - tx(0)); m = round(pad * s)
    E = np.asarray(Image.fromarray(E).resize((K + 2 * m, h + 2 * m), Image.BICUBIC, box=(l - x0 * 256, t - y0 * 256, r - x0 * 256, b - y0 * 256)))
    dot = 111320 / K * math.cos(math.radians(lat + .5))
    gy, gx = np.gradient(np.maximum(E, 0), dot)
    gx, gy = 1.9 * gx, 1.9 * gy
    sh = np.clip((.5 * gx + .5 * gy + .707) / np.sqrt(gx ** 2 + gy ** 2 + 1) / .707, 0, 1.45)
    q = np.clip(E / 2800, 0, 1)[..., None]
    lo, mi, hi = np.array([222, 233, 222]), np.array([238, 238, 228]), np.array([250, 250, 248])
    c = np.where(q < .5, lo + (mi - lo) * q / .5, mi + (hi - mi) * (q - .5) / .5)
    c = c * (.62 + .38 * np.clip(sh, 0, 1) + .06 * np.clip(sh - 1, 0, .45))[..., None]
    f = io.BytesIO(); Image.fromarray(np.clip(c, 0, 255).astype('u1')[m:m + h, m:m + K]).save(f, 'JPEG', quality=72, optimize=True)
    return f.getvalue()

T = {}
def load(d):
    for ty_ in ('segment', 'water', 'division'):
        t = pq.read_table(f'{d}/{ty_}.parquet')
        g = shapely.from_wkb(t['geometry'].to_numpy(zero_copy_only=False))
        T[ty_] = (g, shapely.STRtree(g), {c: t[c].to_pylist() for c in t.column_names if c not in ('geometry', 'bbox', 'names')}, [x['primary'] for x in t['names'].to_pylist()] if 'names' in t.column_names else None)

def parts(g, kind):
    if g.is_empty: return []
    return [x for x in getattr(g, 'geoms', [g]) if x.geom_type == kind and not x.is_empty]

def piece(a):
    lat, lon, out = a
    name = f"{'N' if lat >= 0 else 'S'}{abs(lat):02d}{'E' if lon >= 0 else 'W'}{abs(lon):03d}"
    top = merc(lat + 1); H = (top - merc(lat)) * K; h = round(H)
    P = lambda c: (round((c[0] - lon) * K), round((top - merc(c[1])) * K))
    sq = box(lon, lat, lon + 1, lat + 1)
    def path(lines, tol, least, close=''):
        o = []
        for l in lines:
            l = LineString([((c[0] - lon) * K, (top - merc(c[1])) * K) for c in l.coords])
            if l.length < least: continue
            p = []
            for c in l.simplify(tol).coords:
                q = (round(c[0]), round(c[1]))
                if not p or p[-1] != q: p.append(q)
            if len(p) > 1: o.append('M' + 'L'.join(f'{x} {y}' for x, y in p) + close)
        return ''.join(o)
    def merged(ls): return parts(linemerge(MultiLineString(ls)), 'LineString') if ls else []
    g, tr, col, _ = T['segment']; road = collections.defaultdict(list); refs = collections.defaultdict(list)
    for i in tr.query(sq):
        ls = parts(g[i].intersection(sq), 'LineString'); c = col['class'][i]; road[c] += ls
        if c in ('motorway', 'trunk', 'primary'):
            for r in col['routes'][i] or []:
                if r['ref'] and len(r['ref']) <= 5 and (r['network'] or '').count(':') == 1: refs[(r['network'], r['ref'])] += ls
    shields = []
    for (net, ref), ls in sorted(refs.items(), key=lambda x: -sum(l.length for l in x[1]))[:12]:
        run = max(merged(ls), key=lambda l: l.length, default=None)
        if run is not None and run.length > .12: shields.append([ref, *P(run.interpolate(.5, normalized=True).coords[0])])
    g, tr, col, _ = T['water']; river, lake = [], []
    for i in tr.query(sq):
        q = g[i]
        if 'Line' in q.geom_type:
            if col['class'][i] == 'river': river += parts(q.intersection(sq), 'LineString')
        elif 'Polygon' in q.geom_type and col['subtype'][i] in ('ocean', 'lake', 'reservoir', 'water', 'river', 'pond'):
            if not q.is_valid: q = q.buffer(0)
            for p in parts(q.intersection(sq), 'Polygon'):
                if p.area > 3e-5: lake += [p.exterior] + [r for r in p.interiors if box(*r.bounds).area > 1e-5]
    g, tr, col, names = T['division']; towns = []
    for i in tr.query(sq):
        q = g[i]; pop = col['population'][i] or 0
        if lon <= q.x < lon + 1 and lat <= q.y < lat + 1 and names[i]: towns.append([names[i][:40], *P((q.x, q.y)), pop, {'city': 3, 'town': 2, 'village': 1}.get(col['class'][i], 0)])
    towns.sort(key=lambda t: (-t[4], -t[3])); towns = [[t[0], t[1], t[2], 3 if t[3] >= 50000 else 2 if t[3] >= 5000 else 1 if t[4] else 0] for t in towns[:60]]
    v = dict(v=1, lat=lat, lon=lon, width=K, height=round(H, 3), water=path(lake, 1.1, 4, 'z'), rivers=path(merged(river), 1.4, 20),
             minor=path(merged(road['tertiary']), 1.8, 25), mid=path(merged(road['secondary']), 1.4, 10), major=path(merged(road['motorway'] + road['trunk'] + road['primary']), 1.1, 5), shields=shields, towns=towns)
    if not (v['minor'] or v['mid'] or v['major'] or towns or v['rivers']): return name, 0  # open sea
    with zipfile.ZipFile(f'{out}/{name}.map', 'w') as z:
        for f, b, how in (('lines.json', json.dumps(v, separators=(',', ':'), ensure_ascii=False).encode(), zipfile.ZIP_DEFLATED), ('relief.jpg', relief(lat, lon, h), zipfile.ZIP_STORED), ('LICENSE.txt', LICENSE, zipfile.ZIP_DEFLATED)):
            i = zipfile.ZipInfo(f, (2026, 1, 1, 0, 0, 0)); i.compress_type = how; z.writestr(i, b)
    return name, os.path.getsize(f'{out}/{name}.map')

if __name__ == '__main__':
    W, S, E, N = map(int, sys.argv[1:5]); d, out = sys.argv[5:7]; os.makedirs(out, exist_ok=True); load(d)
    jobs = [(la, lo, out) for la in range(S, N) for lo in range(W, E)]
    total = 0
    with mp.get_context('fork').Pool(os.cpu_count()) as p:
        for name, size in p.imap_unordered(piece, jobs): total += size; print(name, size, flush=True)
    print('all', total)
