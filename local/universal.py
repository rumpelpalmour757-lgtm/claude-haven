from pathlib import Path
import struct
obj=Path(__file__).resolve().parent/'obj'
buf=bytearray(16384)
struct.pack_into('>II',buf,0,0xcafebabe,2)
for i,(arch,cputype) in enumerate([('amd64',0x1000007),('arm64',0x100000c)]):
 b=(obj/('Haven-darwin-'+arch)).read_bytes()
 magic,cpu,sub,kind=struct.unpack_from('<IIII',b)
 assert (magic,cpu,kind)==(0xfeedfacf,cputype,2)
 buf.extend(b'\0'*(-len(buf)%16384))
 struct.pack_into('>IIIII',buf,8+i*20,cpu,sub,len(buf),len(b),14)
 buf.extend(b)
out=obj/'HavenLocal'
out.write_bytes(buf)
out.chmod(0o755)
for i,arch in enumerate(['amd64','arm64']):
 _,_,off,length,align=struct.unpack_from('>IIIII',buf,8+i*20)
 assert off%2**align==0 and buf[off:off+length]==(obj/('Haven-darwin-'+arch)).read_bytes()
