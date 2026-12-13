package trivy

default ignore = false

# Temporary risk acceptance.
# Expires on 2026-12-27 at 00:00 UTC.
# Remove exceptions after updating the runtime base image.

exceptions := {
    "CVE-2026-107494": {
        "pkg:deb/debian/libssl3t64@3.5.7-1~deb13u3?arch=amd64&distro=debian-13.7",
        "pkg:deb/debian/openssl-provider-fips@3.5.7-1~deb13u3?arch=amd64&distro=debian-13.7"
    },
    "CVE-2026-124709": {
        "pkg:deb/debian/libssl3t64@3.5.7-1~deb13u3?arch=amd64&distro=debian-13.7",
        "pkg:deb/debian/openssl-provider-fips@3.5.7-1~deb13u3?arch=amd64&distro=debian-13.7"
    },
    "CVE-2026-124851": {
        "pkg:deb/debian/libzstd1@1.5.7%2Bdfsg-1?arch=amd64&distro=debian-13.7"
    }
}

ignore {
    input.Type == "vulnerability"
    input.Severity == "HIGH"

    time.now_ns() < time.parse_rfc3339_ns("2026-12-27T00:00:00Z")

    exceptions[input.VulnerabilityID][input.PkgIdentifier.PURL]
}