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
        assert not p.stdout.strip(), "failed render emitted a partial manifest"
        return p.stderr
    assert p.returncode == 0, p.stderr
    return {(d["kind"], d["metadata"]["name"]): d for d in yaml.safe_load_all(p.stdout)}


def check_semantics(variant, configure, host, prefix, ranges):
    """Exercise the operator CLI on complete YAML streams, including values Kustomize accepts."""
    with tempfile.TemporaryDirectory() as tmp:
        server = Path(tmp) / "server.yaml"
        platform = Path(tmp) / "platform.yaml"
        platform.write_bytes(subprocess.check_output(["kubectl", "kustomize", variant / "platform"]))
        command = [sys.executable, ROOT / "typescript/scripts/validate-browser-render.py",
                   "--platform", platform, "--server", server]

        def check(error=None, extra=()):
            result = subprocess.run([*command, *extra], capture_output=True, text=True)
            if error is None:
                assert result.returncode == 0, result.stderr
            else:
                assert result.returncode != 0 and error in result.stderr, (error, result.stderr)

        # Each of these inputs is present and Kustomize successfully emits YAML.
        for name, cidr, edge, error in [
            ("", prefix, ranges, "hostname"), ("*.test", prefix, ranges, "hostname"),
            ("gb-dev.home.spukhaus.com", prefix, ranges, "hostname"),
            (host, "", ranges, "network"), (host, "203.0.113.0/24", ranges, "private"),
            (host, "10.42.1.0/24", ranges, "overlaps"), (host, "10.23.45.1/24", ranges, "host bits"),
            (host, "10.23.45.0/255.255.255.0", ranges, "canonical CIDR"),
            (host, prefix, [""], "sourceRange[0]"), (host, prefix, [ranges[0], ""], "sourceRange[1]"),
            (host, prefix, [ranges[0], "bad"], "sourceRange[1]"),
            (host, prefix, [ranges[0], "10.23.46.0/24"], "sourceRange[1]"),
            (host, prefix, [ranges[0], "fd00::/64"], "sourceRange[1]"),
            (host, prefix, [ranges[0], "10.23.45.67/31"], "sourceRange[1]"),
            (host, prefix, list(reversed(ranges)), "sorted"), (host, prefix, ranges * 2, "disjoint"),
            (host, prefix, ["10.23.45.64/32", ranges[0]], "minimal"),
        ]:
            configure(name, cidr, edge)
            server.write_bytes(subprocess.check_output(["kubectl", "kustomize", variant]))
            check(error)

        configure(host, "fd23::/64", ["fd23::1/128"])
        server.write_bytes(subprocess.check_output(["kubectl", "kustomize", variant]))
        check()
        configure(host, prefix, ranges)
        objects = render(variant)
        # Argo tracking on the desired resource and unwrapped base64 preserve identity and bytes.
        route = objects["Ingress", "gb-browser"]
        route["metadata"]["annotations"]["argocd.argoproj.io/tracking-id"] = (
            "gb-dev-server:networking.k8s.io/Ingress:gb-dev/gb-browser")
        bundle_key, = [k for k in objects if k[1].startswith("gb-browser-bundle-")]
        data = objects[bundle_key]["binaryData"]
        data["browser.zip"] = "".join(data["browser.zip"].splitlines())
        policy_key, = [k for k in objects if k[1].startswith("gb-browser-policy-")]
        server.write_text(yaml.safe_dump_all(objects.values()))
        check()

        def replace(key, path, value):
            changed = copy.deepcopy(objects)
            target = changed[key]
            for part in path[:-1]:
                target = target[part]
            target[path[-1]] = value
            server.write_text(yaml.safe_dump_all(changed.values()))

        ingress = ("Ingress", "gb-browser")
        middleware = ("Middleware", "gb-browser-private")
        for key, path, value, error in [
            (ingress, ["spec", "tls", 0, "hosts", 0], "other.test", "Ingress/gb-browser"),
            (ingress, ["spec", "rules", 0, "host"], "other.test", "Ingress/gb-browser"),
            (ingress, ["metadata", "annotations", "traefik.ingress.kubernetes.io/router.middlewares"],
             "", "Ingress/gb-browser"),
            (ingress, ["spec", "rules", 0, "http", "paths", 0, "backend", "service", "name"],
             "gb-player", "Ingress/gb-browser"),
            (middleware, ["spec", "ipAllowList", "sourceRange"], [], "nonempty sourceRange"),
            (middleware, ["spec", "ipAllowList", "ipStrategy"], {"depth": 1}, "Middleware/gb-browser-private"),
            (middleware, ["metadata", "annotations", "gb-browser-first-edge-range"], ranges[1], "Middleware/gb-browser-private"),
            (("Service", "gb-browser"), ["spec", "type"], "NodePort", "Service/gb-browser"),
            (("StatefulSet", "gb-engine"), ["spec", "template", "spec", "containers", 0, "args"], [], "StatefulSet/gb-engine"),
            (policy_key, ["data", "GB_DEV_BROWSER_SHA256"], "0" * 64, "SHA"),
            (bundle_key, ["binaryData", "browser.zip"], "YQ==", "SHA"),
            (bundle_key, ["immutable"], False, "ConfigMap/gb-browser-bundle"),
        ]:
            replace(key, path, value)
            check(error)

        # The ordinary gate rejects every added env entry. An explicit operator
        # expectation admits only that exact literal in the server container.
        chosen = "Ember Scouts,Vesper"
        configured = copy.deepcopy(objects)
        engine, = configured["StatefulSet", "gb-engine"]["spec"]["template"]["spec"]["containers"]
        engine["env"].append({"name": "GB_DEV_BROWSER_SIGN_IN_SPECIES", "value": chosen})
        server.write_text(yaml.safe_dump_all(configured.values()))
        check("StatefulSet/gb-engine")
        check(extra=["--sign-in-species", chosen])
        check("StatefulSet/gb-engine", ["--sign-in-species", "Vesper"])
        for invalid in ("", "A,,B", "A,a", "$(ENV)", "A" * 33, ",".join(str(i) for i in range(17))):
            check("invalid dev browser sign-in labels", ["--sign-in-species", invalid])
        engine["env"][-1] = {"name": "GB_DEV_BROWSER_SIGN_IN_SPECIES", "valueFrom": {"secretKeyRef": {
            "name": "synthetic", "key": "synthetic"}}}
        server.write_text(yaml.safe_dump_all(configured.values()))
        check("StatefulSet/gb-engine", ["--sign-in-species", chosen])

        changed = copy.deepcopy(objects)
        changed[bundle_key]["binaryData"]["browser.zip"] = "YQ=="
        changed[policy_key]["data"]["GB_DEV_BROWSER_SHA256"] = hashlib.sha256(b"a").hexdigest()
        server.write_text(yaml.safe_dump_all(changed.values()))
        check("SHA")

        server.write_text(yaml.safe_dump_all(objects.values()))
        platform_objects = render(variant / "platform")
        fence = platform_objects["NetworkPolicy", "gb-engine-allow-browser-from-traefik"]
        fence["spec"]["ingress"][0].pop("from")
        platform.write_text(yaml.safe_dump_all(platform_objects.values()))
        check("NetworkPolicy/gb-engine-allow-browser-from-traefik")


def check_release(variant, rebuilt_zip):
    """Append synthetic Application patches in Argo's order to the shipped release."""
    manifest = variant / "kustomization.yaml"
    release = yaml.safe_load(manifest.read_text())
    prefix = "10.23.45.0/24"
    ranges = ["10.23.45.65/32", CLIENT]
    edge_target = {"group": "traefik.io", "version": "v1alpha1", "kind": "Middleware", "name": "gb-browser-private"}

    def configure(host, cidr, edge):
        config = copy.deepcopy(release)
        settings = [{"op": "add", "path": "/data/" + key, "value": value}
                    for key, value in [("GB_DEV_BROWSER_HOST", host), ("GB_DEV_BROWSER_CLIENT_CIDR", cidr)]
                    if value is not None]
        if settings:
            config["patches"].append({"target": {"kind": "ConfigMap", "name": "gb-browser-policy"},
                                      "patch": yaml.safe_dump(settings)})
        if edge is not None:
            config["patches"].append({"target": edge_target, "patch": yaml.safe_dump([
                {"op": "add", "path": "/spec/ipAllowList/sourceRange", "value": edge}])})
        manifest.write_text(yaml.safe_dump(config, sort_keys=False))

    for host in (None, HOST):
        for cidr in (None, prefix):
            for edge in (None, [], ranges):
                if host and cidr and edge:
                    continue
                configure(host, cidr, edge)
                expected = ("data.GB_DEV_BROWSER_HOST" if host is None else
                            "data.GB_DEV_BROWSER_CLIENT_CIDR" if cidr is None else "spec.ipAllowList.sourceRange.0")
                assert expected in render(variant, valid=False), (host, cidr, edge)

    check_semantics(variant, configure, HOST, prefix, ranges)
    configure(HOST, prefix, ranges)
    objects = render(variant)
    route = objects["Ingress", "gb-browser"]["spec"]
    assert route["rules"][0]["host"] == route["tls"][0]["hosts"][0] == HOST
    edge = objects["Middleware", "gb-browser-private"]
    assert edge["spec"] == {"ipAllowList": {"sourceRange": ranges}}
    assert edge["metadata"]["annotations"] == {"gb-browser-client-cidr": prefix, "gb-browser-first-edge-range": ranges[0]}

    pod = objects["StatefulSet", "gb-engine"]["spec"]["template"]["spec"]
    container, = pod["containers"]
    settings_name = next(e["valueFrom"]["configMapKeyRef"]["name"] for e in container["env"]
                         if e["name"] == "GB_DEV_BROWSER_SHA256")
    bundle_name = next(v["configMap"]["name"] for v in pod["volumes"] if v["name"] == "browser")
    bundle = objects["ConfigMap", bundle_name]
    assert bundle["immutable"] is True
    assert bundle["metadata"]["annotations"] == {"argocd.argoproj.io/sync-options": "ServerSideApply=true"}
    shipped = (variant / "release/browser.zip").read_bytes()
    assert base64.b64decode(bundle["binaryData"]["browser.zip"]) == shipped == rebuilt_zip
    assert objects["ConfigMap", settings_name]["data"] == {
        "GB_DEV_BROWSER_HOST": HOST, "GB_DEV_BROWSER_CLIENT_CIDR": prefix,
        "GB_DEV_BROWSER_SHA256": hashlib.sha256(rebuilt_zip).hexdigest(),
    }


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
    check_release(variant, (server / "browser.zip").read_bytes())
    subprocess.run([sys.executable, ROOT / ".github/scripts/set_image_digest.py",
                    "--file", root / "apps/dev/server/kustomization.yaml",
                    "--image", "ghcr.io/phreddrick/gb-server", "--digest", DIGEST], check=True)
    assert "/spec/template/spec/containers/0/image" in render(variant, valid=False)  # release guard vs changed pin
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
