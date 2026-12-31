# Fetches the open map data for a region: fetch.py WEST SOUTH EAST NORTH OUTDIR
import sys, time, os, pyarrow.dataset as ds, pyarrow.fs as fs, pyarrow.compute as pc, pyarrow.parquet as pq
W,S,E,N=map(float,sys.argv[1:5]); out=sys.argv[5]; os.makedirs(out,exist_ok=True)
REL=os.environ.get('OVERTURE','2026-12-16.0')
s3=fs.S3FileSystem(anonymous=True,region='us-west-2')
box=(pc.field('bbox','xmin')<E)&(pc.field('bbox','xmax')>W)&(pc.field('bbox','ymin')<N)&(pc.field('bbox','ymax')>S)
big=(pc.field('bbox','xmax')-pc.field('bbox','xmin')>.004)|(pc.field('bbox','ymax')-pc.field('bbox','ymin')>.004)
want=[('divisions','division',['names','subtype','class','population','geometry'],pc.field('subtype')=='locality'),
 ('base','water',['subtype','class','geometry','bbox'],big),
 ('transportation','segment',['class','routes','geometry','bbox'],pc.field('class').isin(['motorway','trunk','primary','secondary','tertiary']))]
for th,ty,cols,ex in want:
  t=time.time(); d=ds.dataset(f'overturemaps-us-west-2/release/{REL}/theme={th}/type={ty}/',filesystem=s3,format='parquet')
  tb=d.to_table(columns=cols,filter=box&ex); pq.write_table(tb,f'{out}/{ty}.parquet'); print(ty,len(tb),round(time.time()-t),'s',flush=True)
