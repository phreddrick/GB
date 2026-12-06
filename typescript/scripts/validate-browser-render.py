"""Check the final desired platform and server manifests before a manual gb-dev browser sync."""

import argparse
import base64
import hashlib
import ipaddress
import json
from pathlib import Path
import re
import shutil
import subprocess
import sys
import tempfile

import yaml

from browser_policy import MAX_BUNDLE_BYTES, validate_policy


KUSTOMIZE = Path(__file__).resolve().parents[2] / "deploy/kustomize"
VARIANT = Path("optional/dev-browser")
EDGE = ("Middleware", "gb-browser-private")
SAFE_LOADER = getattr(yaml, "CSafeLoader", yaml.SafeLoader)


class ManifestLoader(SAFE_LOADER):
    def construct_mapping(self, node, deep=False):
        mapping = super().construct_mapping(node, deep)
        if len(mapping) != len(node.value):
            raise ValueError("duplicate YAML mapping key")
        return mapping


def resources(text, application):
    objects = {}
    for obj in yaml.load_all(text, Loader=ManifestLoader):
        if obj is None:
            continue
        meta = obj["metadata"]
        kind, name = obj["kind"], meta["name"]
        if meta.get("namespace") != "gb-dev" or (kind, name) in objects:
            raise ValueError(f"duplicate resource or wrong namespace for {kind}/{name}")
        annotations = meta.get("annotations", {})
        tracking = "argocd.argoproj.io/tracking-id"
        if tracking in annotations:
            group = obj["apiVersion"].rpartition("/")[0]
            if annotations.pop(tracking) != f"{application}:{group}/{kind}:gb-dev/{name}":
                raise ValueError(f"unexpected Argo tracking identity for {kind}/{name}")
            if not annotations:
                del meta["annotations"]
        objects[kind, name] = obj
    return objects


def config_map(objects, prefix):
    matches = [obj for (kind, name), obj in objects.items()
               if kind == "ConfigMap" and re.fullmatch(prefix + "-[a-z0-9]{10}", name)]
    if len(matches) != 1:
        raise ValueError(f"expected exactly one content-named {prefix} ConfigMap")
    return matches[0]


def edge_ranges(edge, clients):
    values = edge["spec"]["ipAllowList"]["sourceRange"]
    if not isinstance(values, list) or not values:
        raise ValueError("browser edge requires a nonempty sourceRange list")
    networks = []
    for index, value in enumerate(values):
        try:
            if not isinstance(value, str):
                raise ValueError
            network = ipaddress.ip_network(value, strict=True)
            if ("%" in value or str(network) != value or network.version != clients.version
                    or not network.subnet_of(clients)):
                raise ValueError
        except ValueError:
            raise ValueError(f"sourceRange[{index}] must be a canonical subnet of the Go prefix") from None
        networks.append(network)
    if networks != list(ipaddress.collapse_addresses(networks)):
        raise ValueError("sourceRange must be sorted, disjoint and in minimal CIDR form")
    return values


def same_resources(actual, expected, application):
    if actual.keys() != expected.keys():
        raise ValueError(f"{application} resource set differs from the reviewed public overlay")
    for key, obj in expected.items():
        # Comparing JSON preserves type distinctions such as true versus 1.
        if json.dumps(actual[key], sort_keys=True) != json.dumps(obj, sort_keys=True):
            raise ValueError(f"{application} {key[0]}/{key[1]} differs from the reviewed public overlay")


def render(path, application):
    result = subprocess.run(["kubectl", "kustomize", path], capture_output=True, check=True)
    return resources(result.stdout, application)


def sign_in_species(value):
    # Match parseSignInSpecies in the server. The expected literal comes from
    # the operator independently of the manifest being checked.
    names = value.split(",")
    if (len(value) > 527 or len(names) > 16
            or any(not re.fullmatch("[A-Za-z0-9]([A-Za-z0-9 '-]{0,30}[A-Za-z0-9])?", name) for name in names)
            or len({name.lower() for name in names}) != len(names)):
        raise argparse.ArgumentTypeError("invalid dev browser sign-in labels")
    return value


def validate(platform, server, species):
    policy = config_map(server, "gb-browser-policy")["data"]
    host, cidr = policy["GB_DEV_BROWSER_HOST"], policy["GB_DEV_BROWSER_CLIENT_CIDR"]
    clients = validate_policy(host, cidr)
    if str(clients) != cidr or "%" in cidr:
        raise ValueError("Go client prefix must use canonical CIDR notation")
    ranges = edge_ranges(server[EDGE], clients)

    release = KUSTOMIZE / VARIANT / "release"
    shipped = (release / "browser.zip").read_bytes()
    digest = hashlib.sha256(shipped).hexdigest()
    bundle = config_map(server, "gb-browser-bundle")
    encoded = bundle["binaryData"]["browser.zip"]
    # Kustomize wraps base64; Argo may serialize the same bytes on one line.
    compact = encoded.replace("\n", "").replace("\r", "")
    if (not 0 < len(shipped) <= MAX_BUNDLE_BYTES or policy["GB_DEV_BROWSER_SHA256"] != digest
            or base64.b64decode(compact, validate=True) != shipped):
        raise ValueError("mounted ZIP and configured SHA must match the bounded release bundle")

    # Independently render the public standalone fixture. Only the selected policy
    # is variable; the image guard, route, port, mount and inherited objects are fixed.
    with tempfile.TemporaryDirectory() as tmp:
        root = Path(tmp) / "kustomize"
        shutil.copytree(KUSTOMIZE, root)
        fixture = root / VARIANT / "server"
        (fixture / "browser.zip").write_bytes(shipped)
        shutil.copyfile(release / "image-guard.json", fixture / "image-guard.json")
        (fixture / "browser.env").write_text(
            f"GB_DEV_BROWSER_HOST={host}\nGB_DEV_BROWSER_CLIENT_CIDR={cidr}\nGB_DEV_BROWSER_SHA256={digest}\n")
        expected = render(fixture, "gb-dev-server")
    if species is not None:
        containers = expected["StatefulSet", "gb-engine"]["spec"]["template"]["spec"]["containers"]
        engine, = [c for c in containers if c["name"] == "gb-server"]
        engine["env"].append({"name": "GB_DEV_BROWSER_SIGN_IN_SPECIES", "value": species})
    expected_edge = expected[EDGE]
    expected_edge["spec"]["ipAllowList"]["sourceRange"] = ranges
    expected_edge["metadata"]["annotations"] = {"gb-browser-client-cidr": cidr, "gb-browser-first-edge-range": ranges[0]}
    expected_bundle = config_map(expected, "gb-browser-bundle")
    expected_bundle["metadata"]["annotations"] = {"argocd.argoproj.io/sync-options": "ServerSideApply=true"}
    # Compare the remaining object fields after validating the mounted bytes above.
    bundle["binaryData"]["browser.zip"] = expected_bundle["binaryData"]["browser.zip"]
    same_resources(server, expected, "gb-dev-server")
    same_resources(platform, render(KUSTOMIZE / VARIANT / "platform", "gb-dev-platform"), "gb-dev-platform")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--platform", type=Path, required=True)
    parser.add_argument("--server", type=Path, required=True)
    parser.add_argument("--sign-in-species", type=sign_in_species, help="independently approved comma-separated labels")
    args = parser.parse_args()
    try:
        validate(resources(args.platform.read_bytes(), "gb-dev-platform"),
                 resources(args.server.read_bytes(), "gb-dev-server"), args.sign_in_species)
    except (OSError, KeyError, TypeError, ValueError, AttributeError, subprocess.CalledProcessError, yaml.YAMLError) as err:
        parser.exit(1, f"Browser pre-sync check failed: {err}\n")
    print("Browser platform and server renders passed the public pre-sync check.")


if __name__ == "__main__":
    main()
