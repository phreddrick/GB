"""Host and client-prefix validation shared by packaging and pre-sync checks."""

import ipaddress
import re


MAX_BUNDLE_BYTES = 900 * 1024


def validate_policy(host, client_cidr):
    if not isinstance(host, str) or not isinstance(client_cidr, str):
        raise ValueError("browser host and client prefix must be strings")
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
    return clients
