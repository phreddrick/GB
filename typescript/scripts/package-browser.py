"""Package the built browser pages and their Vite assets for a read-only mount."""

import argparse
import hashlib
import io
import ipaddress
import json
from pathlib import Path
import re
import zipfile


def package(dist):
    pages = {"racegen/index.html", "game/index.html", "game/home/index.html"}
    found = set()
    archive = io.BytesIO()
    with zipfile.ZipFile(archive, "w") as bundle:
        for path in sorted(dist.rglob("*")):
            name = path.relative_to(dist).as_posix()
            if path.is_symlink():
                raise ValueError(f"unexpected symlink {name}")
            if path.is_dir():
                continue
            if name not in pages and not re.fullmatch(r"assets/[A-Za-z0-9_-]+\.(css|js)", name):
                raise ValueError(f"unexpected build output {name}")
            found.add(name)
            entry = zipfile.ZipInfo(name, (1980, 1, 1, 0, 0, 0))
            entry.create_system = 3
            entry.external_attr = 0o100444 << 16
            bundle.writestr(entry, path.read_bytes(), compress_type=zipfile.ZIP_STORED)
    if not pages <= found or not any(name.endswith(".js") for name in found):
        raise ValueError("incomplete browser build")
    if archive.tell() > 900 * 1024:
        raise ValueError("browser bundle exceeds the dev ConfigMap budget")
    return archive.getvalue()


def policy(host, client_cidr, data):
    labels = host.split(".")
    if (len(labels) < 2 or len(host) > 253 or labels[-1].isdigit()
            or any(not re.fullmatch(r"[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?", label)
                   for label in labels)
            or host == "gb-dev.home.spukhaus.com"):
        raise ValueError("choose a separate DNS hostname for the dev browser")
    clients = ipaddress.ip_network(client_cidr, strict=True)
    # gb-dev RKE2 allocations from k8s-helpers/rke2/nodes.yaml.
    cluster = (ipaddress.ip_network("10.42.0.0/16"), ipaddress.ip_network("10.43.0.0/16"))
    if clients.version == 4 and any(clients.overlaps(block) for block in cluster):
        raise ValueError("client prefix overlaps a cluster pod or service network")
    private = ["10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", "fc00::/7"]
    if not any(clients.version == block.version and clients.subnet_of(block)
               for block in map(ipaddress.ip_network, private)):
        raise ValueError("choose an explicitly approved private client prefix")
    return (f"GB_DEV_BROWSER_HOST={host}\nGB_DEV_BROWSER_CLIENT_CIDR={clients}\n"
            f"GB_DEV_BROWSER_SHA256={hashlib.sha256(data).hexdigest()}\n")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("output", type=Path, help="destination ZIP file")
    parser.add_argument("--host", help="approved dedicated dev browser DNS name")
    parser.add_argument("--client-cidr", help="approved private TCP peer prefix at Traefik")
    parser.add_argument("--server-digest", help="approved compatible gb-server digest from its published record")
    args = parser.parse_args()
    data = package(Path(__file__).resolve().parents[1] / "dist")
    if any(value is not None for value in (args.host, args.client_cidr, args.server_digest)):
        if not args.host or not args.client_cidr or not args.server_digest or args.output.name != "browser.zip":
            parser.error("the dev overlay needs --host, --client-cidr, --server-digest and an output named browser.zip")
        if not re.fullmatch(r"sha256:[0-9a-f]{64}", args.server_digest) or args.server_digest == "sha256:" + "0" * 64:
            parser.error("expected a published manifest digest")
        settings = policy(args.host, args.client_cidr, data)
        # A JSON Patch test guards the inherited pin without changing it.
        guard = [{"op": "test", "path": "/spec/template/spec/containers/0/image",
                  "value": "ghcr.io/phreddrick/gb-server@" + args.server_digest}]
        args.output.with_name("image-guard.json").write_text(json.dumps(guard, indent=2) + "\n")
        args.output.with_name("browser.env").write_text(settings)
    args.output.write_bytes(data)
