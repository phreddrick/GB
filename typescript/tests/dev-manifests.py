"""Offline structural check of both optional gb-dev renders. Run after npm run build."""

import base64
import copy
import hashlib
import shutil
import subprocess
import sys
import tempfile
from pathlib import Path

import yaml


ROOT = Path(__file__).resolve().parents[2]
PACK = ROOT / "typescript/scripts/package-browser.py"
HOST = "browser.test"
CLIENT = "10.23.45.67/32"
DIGEST = "sha256:" + "a1" * 32


def render(path, valid=True):
    p = subprocess.run(["kubectl", "kustomize", path], capture_output=True, text=True)
    if not valid:
        assert p.returncode != 0, "incomplete or incompatible variant rendered"
        return
    assert p.returncode == 0, p.stderr
    return {(d["kind"], d["metadata"]["name"]): d for d in yaml.safe_load_all(p.stdout)}


def check(directory):
    root = directory / "kustomize"
    source = ROOT / "deploy/kustomize"
    generated = ["browser.zip", "browser.env", "image-guard.json"]
    shutil.copytree(source, root, ignore=lambda path, names: generated
                    if Path(path) == source / "optional/dev-browser/server" else [])
    variant = root / "optional/dev-browser"
    server = variant / "server"
    render(server, valid=False)
    args = [sys.executable, str(PACK), str(server / "browser.zip"), "--server-digest", DIGEST]
    for host, cidr in [(HOST, "0.0.0.0/0"), (HOST, "203.0.113.1/32"),
                       ("gb-dev.home.spukhaus.com", CLIENT), ("*.test", CLIENT)]:
        assert subprocess.run(args + ["--host", host, "--client-cidr", cidr],
                              capture_output=True).returncode != 0
    for cidr in ("10.0.0.0/8", "10.42.0.0/15", "10.42.0.0/16", "10.43.0.0/16",
                 "10.42.1.0/24", "10.43.0.10/32", "10.42.255.255/32", "10.43.255.255/32"):
        result = subprocess.run(args + ["--host", HOST, "--client-cidr", cidr],
                                capture_output=True, text=True)
        assert result.returncode != 0 and "overlaps a cluster pod or service network" in result.stderr, cidr
    assert subprocess.run(args + ["--host", HOST, "--client-cidr", "10.41.255.255/24"],
                          capture_output=True).returncode != 0
    assert all(not (server / name).exists() for name in generated)
    for cidr in ("10.41.255.255/32", "10.44.0.0/24", "10.99.0.7/32", "fd23::/64", CLIENT):
        subprocess.run(args + ["--host", HOST, "--client-cidr", cidr], check=True)
        assert f"GB_DEV_BROWSER_CLIENT_CIDR={cidr}\n" in (server / "browser.env").read_text()

    # Test the real ignore rules in the disposable copy. Sibling files of the
    # same names and the overlay manifests must remain visible to Git.
    subprocess.run(["git", "init", "--quiet", root], check=True)
    paths = [str((server / name).relative_to(root)) for name in generated]
    controls = [str((variant / name).relative_to(root)) for name in generated]
    controls.append(str((server / "engine.yaml").relative_to(root)))
    ignored = subprocess.check_output(["git", "-c", "core.excludesFile=/dev/null", "check-ignore",
                                       "--", *paths, *controls], cwd=root, text=True).splitlines()
    assert ignored == paths and all((root / path).is_file() for path in paths)
    render(server, valid=False)  # a valid release bundle with the wrong inherited image
    subprocess.run([sys.executable, ROOT / ".github/scripts/set_image_digest.py",
                    "--file", root / "apps/dev/server/kustomization.yaml",
                    "--image", "ghcr.io/phreddrick/gb-server", "--digest", DIGEST], check=True)
    platform = render(variant / "platform")
    policy = platform.pop(("NetworkPolicy", "gb-engine-allow-browser-from-traefik"))["spec"]
    assert platform == render(root / "apps/dev/platform")
    expected = copy.deepcopy(platform["NetworkPolicy", "gb-engine-allow-player-from-traefik"]["spec"])
    expected["ingress"][0]["ports"][0]["port"] = "browser"
    assert policy == expected
    objects = render(server)
    assert all(o["metadata"]["namespace"] == "gb-dev" for o in objects.values())
    ingress = objects.pop(("Ingress", "gb-browser"))
    annotations = ingress["metadata"]["annotations"]
    assert annotations == {
        "cert-manager.io/cluster-issuer": "letsencrypt-production-cloudflare",
        "traefik.ingress.kubernetes.io/router.entrypoints": "websecure",
        "traefik.ingress.kubernetes.io/router.tls": "true",
        "traefik.ingress.kubernetes.io/router.middlewares": "gb-dev-gb-browser-private@kubernetescrd"}
    assert ingress["spec"]["ingressClassName"] == "traefik"
    assert ingress["spec"]["tls"] == [{"hosts": [HOST], "secretName": "gb-browser-tls"}]
    assert ingress["spec"]["rules"] == [{"host": HOST, "http": {"paths": [{
        "path": "/", "pathType": "Prefix", "backend": {"service": {
            "name": "gb-browser", "port": {"name": "browser"}}}}]}}]
    assert objects.pop(("Middleware", "gb-browser-private"))["spec"] == {"ipAllowList": {"sourceRange": [CLIENT]}}
    service = objects.pop(("Service", "gb-browser"))["spec"]
    assert service == {"type": "ClusterIP", "selector": policy["podSelector"]["matchLabels"],
                       "ports": [{"name": "browser", "port": 8082, "protocol": "TCP", "targetPort": "browser"}]}
    old = render(root / "apps/dev/server")
    pod = objects["StatefulSet", "gb-engine"]["spec"]["template"]["spec"]
    container, = pod["containers"]
    assert container.pop("args") == ["-dev-browser"]
    container["ports"].remove({"name": "browser", "containerPort": 8082, "protocol": "TCP"})
    container["volumeMounts"].remove({"name": "browser", "mountPath": "/var/run/gb-browser", "readOnly": True})
    volume, = [v for v in pod["volumes"] if v["name"] == "browser"]
    pod["volumes"].remove(volume)
    bundle = objects.pop(("ConfigMap", volume["configMap"]["name"]))
    data = (server / "browser.zip").read_bytes()
    assert bundle["immutable"] and base64.b64decode(bundle["binaryData"]["browser.zip"]) == data
    env = {e["name"]: e for e in container["env"] if e["name"].startswith("GB_DEV_BROWSER_")}
    assert len(env) == 6
    container["env"] = [e for e in container["env"] if e["name"] not in env]
    assert env["GB_DEV_BROWSER_NAMESPACE"]["valueFrom"] == {"fieldRef": {"fieldPath": "metadata.namespace"}}
    assert env["GB_DEV_BROWSER_ADDR"]["value"] == "0.0.0.0:8082"
    assert env["GB_DEV_BROWSER_DIR"]["value"] == "/var/run/gb-browser"
    policy_name = env["GB_DEV_BROWSER_HOST"]["valueFrom"]["configMapKeyRef"]["name"]
    settings = objects.pop(("ConfigMap", policy_name))["data"]
    assert settings == {"GB_DEV_BROWSER_HOST": HOST, "GB_DEV_BROWSER_CLIENT_CIDR": CLIENT,
                        "GB_DEV_BROWSER_SHA256": hashlib.sha256(data).hexdigest()}
    for key in settings:
        assert env[key]["valueFrom"] == {"configMapKeyRef": {"name": policy_name, "key": key}}
    assert objects == old, "the optional render altered an unrelated dev field"


if __name__ == "__main__":
    with tempfile.TemporaryDirectory() as tmp:
        check(Path(tmp))
    print("Private dev render and input refusals passed. All inherited resources matched.")
