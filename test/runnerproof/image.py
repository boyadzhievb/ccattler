"""Writes an image archive with one static program: image.py PROGRAM REFERENCE OUTPUT. No builder is needed."""
import hashlib, io, json, sys, tarfile

program, reference, output = sys.argv[1:4]


def add(archive, name, data, mode=0o644):
    """Adds one file with fixed metadata."""
    entry = tarfile.TarInfo(name)
    entry.size, entry.mode = len(data), mode
    archive.addfile(entry, io.BytesIO(data))


layer = io.BytesIO()
with tarfile.open(fileobj=layer, mode="w") as archive:
    add(archive, "probe", open(program, "rb").read(), 0o755)
layer = layer.getvalue()
config = json.dumps({"architecture": "amd64", "os": "linux", "config": {"Entrypoint": ["/probe"]},
                     "rootfs": {"type": "layers", "diff_ids": ["sha256:" + hashlib.sha256(layer).hexdigest()]}}).encode()
manifest = json.dumps([{"Config": "config.json", "RepoTags": [reference], "Layers": ["layer.tar"]}]).encode()
with tarfile.open(output, "w") as archive:
    add(archive, "config.json", config)
    add(archive, "layer.tar", layer)
    add(archive, "manifest.json", manifest)
