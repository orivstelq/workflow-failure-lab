"""Build a native archive from the exact tracked tree. Requires Go and Python 3.9+."""
import gzip
import hashlib
import io
import json
import os
import platform
import subprocess
import sys
import tarfile
import tempfile
from pathlib import Path

def run(args, cwd, env=None):
    return subprocess.check_output(args, cwd=cwd, env=env)

def main():
    native = {("Darwin", "arm64"): "darwin_arm64", ("Linux", "x86_64"): "linux_amd64"}
    if len(sys.argv) not in (3, 4) or sys.argv[1:3] != ["v1.0.0", native.get((platform.system(), platform.machine()))]:
        sys.exit("Use package.sh v1.0.0 NATIVE_PLATFORM [OUTPUT_DIRECTORY].")
    repo = Path(__file__).resolve().parents[1]
    if run(["git", "status", "--porcelain", "--untracked-files=normal"],repo).strip():
        sys.exit("Commit the source and package from a clean checkout.")
    if run(["go", "env", "GOVERSION"],repo).strip()!=b"go1.27.5":
        sys.exit("Go 1.27.5 required.")
    base = "wflab_" + "_".join(sys.argv[1:3])
    out = Path(sys.argv[3]).resolve() if len(sys.argv)==4 else repo/"dist"
    out.mkdir(parents=True, exist_ok=True)
    archive=out/(base+".tar.gz")
    sidecar=out/(archive.name+".sha256")
    if any(os.path.lexists(x) for x in (archive,sidecar)):
        sys.exit("Output file already exists.")
    rev=run(["git","rev-parse","HEAD"],repo).decode().strip()
    epoch=int(run(["git","show","-s","--format=%ct",rev],repo))
    goos,goarch=sys.argv[2].split("_")
    env=dict(os.environ,CGO_ENABLED="0",GOTELEMETRY="off",GOWORK="off",GOFLAGS="-mod=readonly",
             GOOS=goos,GOARCH=goarch,GOARM64="v8.0",GOAMD64="v1",GOEXPERIMENT="",GOTOOLCHAIN="local",GOENV="off")
    with tempfile.TemporaryDirectory(prefix="wflab-pkg-") as tmp:
        root=Path(tmp);src=root/"src";src.mkdir()
        # Only Git-produced entries from this repository are accepted.
        with tarfile.open(fileobj=io.BytesIO(run(["git","archive","--format=tar",rev],repo))) as tar:
            for member in tar:
                name=Path(member.name)
                if name.is_absolute() or ".." in name.parts or not(member.isdir() or member.isfile()):
                    sys.exit("Unsupported Git entry.")
                dest=src/name
                if member.isdir():dest.mkdir(exist_ok=True)
                else:dest.write_bytes(tar.extractfile(member).read())
        binary=root/"wflab"
        run(["go","build","-trimpath","-buildvcs=false","-ldflags","-s -w -buildid= -X main.commit="+rev,"-o",str(binary),"./cmd/wflab"],src,env)
        if sys.platform=="darwin":
            run(["codesign","--force","--sign","-","--timestamp=none",str(binary)],src)
            run(["codesign","--verify","--strict",str(binary)],src)
        meta=json.loads(run([str(binary),"version"],src))
        expected={"version":sys.argv[1][1:],"commit":rev,"os":goos,"arch":goarch,"go":"go1.27.5"}
        if any(meta.get(k)!=v for k,v in expected.items()):sys.exit("Executable metadata disagrees with requested release.")
        goroot=Path(run(["go","env","GOROOT"],src).decode().strip())
        go_license=next(p for p in (goroot/"LICENSE",goroot.parent/"LICENSE") if p.is_file())
        notices=[b"Go standard library\n"+go_license.read_bytes()]
        tpl='{{with .Module}}{{if not .Main}}{{.Path}} {{.Version}} {{.Dir}}{{end}}{{end}}'
        modules=set(run(["go","list","-deps","-f",tpl,"./cmd/wflab"],src,env).decode().splitlines())-{""}
        for row in sorted(modules):
            module,version,directory=row.split(" ",2)
            licenses=sorted(p for p in Path(directory).iterdir() if p.is_file() and p.name.upper().startswith(("LICENSE","NOTICE","COPYING","COPYRIGHT","UNLICENSE")))
            if not licenses:sys.exit("Missing dependency license for "+module)
            for p in licenses:notices.append(f"{module} {version} / {p.name}\n".encode()+p.read_bytes())
        # Components come from the exact GOOS/GOARCH build, excluding test tooling.
        components=[{"type":"library","name":"Go standard library","version":meta["go"]},
                    {"type":"library","name":"SQLite","version":meta["sqlite"]}]
        for row in sorted(modules):
            module,version,_=row.split(" ",2)
            components.append({"type":"library","name":module,"version":version,
                               "purl":f"pkg:golang/{module}@{version}"})
        bom={"bomFormat":"CycloneDX","specVersion":"1.6","version":1,
             "metadata":{"component":{"type":"application","name":"wflab","version":meta["version"],
                         "hashes":[{"alg":"SHA-256","content":hashlib.sha256(binary.read_bytes()).hexdigest()}],
                         "properties":[{"name":"wflab:commit","value":rev},{"name":"wflab:platform","value":sys.argv[2]}]}},
             "components":components}
        files={"wflab":binary.read_bytes(),"THIRD_PARTY_NOTICES.txt":b"\n\n".join(notices),"LICENSE":(src/"LICENSE").read_bytes(),"README.md":(src/"README.md").read_bytes(),"reservation.json":(src/"internal/lab/reservation.json").read_bytes()}
        files["sbom.cdx.json"]=json.dumps(bom,sort_keys=True,indent=2).encode()+b"\n"
        for name in ("INSTALL.md","CHANGELOG.md","SECURITY.md"):
            files[name]=(src/name).read_bytes()
        for dirname in ("examples","docs"):
            for p in sorted((src/dirname).rglob("*")):
                if p.is_file():files[p.relative_to(src).as_posix()]=p.read_bytes()
        with archive.open("xb") as fd, gzip.GzipFile(filename="",mode="wb",fileobj=fd,mtime=0) as zipped, tarfile.open(fileobj=zipped,mode="w|") as tar:
            for name,data in sorted(files.items()):
                info=tarfile.TarInfo(base+"/"+name);info.size=len(data);info.mtime=epoch;info.mode=0o755 if name=="wflab" or name.endswith(".sh") else 0o644
                tar.addfile(info,io.BytesIO(data))
        digest=hashlib.sha256(archive.read_bytes()).hexdigest()
        with sidecar.open("x") as fd:fd.write(digest+"  "+archive.name+"\n")
        print(digest,archive)
if __name__ == "__main__":
    main()
