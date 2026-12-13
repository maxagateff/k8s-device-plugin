
#!/usr/bin/env bash
# SPDX-License-Identifier: Apache-2.0

set -Eeuo pipefail

NS=gpu-device-plugin-e2e
RELEASE=gpu-device-plugin-e2e
PREFIX=gpu-e2e.example.com

CHART=${HELM_CHART_PATH:-deployments/helm/nvidia-device-plugin}
RESULTS=test-results/e2e

RUN_ID=${E2E_RUN_ID:-${CI_JOB_ID:-}}
NODE=${E2E_NODE:-}
LOCK=e2e-state

mkdir -p "$RESULTS"

die() {
    echo "ERROR: $*" >&2
    exit 1
}

k() {
    kubectl --request-timeout=20s "$@"
}

n() {
    k -n "$NS" "$@"
}

h() {
    helm "$@" --namespace "$NS"
}

node_json() {
    k get node "$NODE" -o json
}

wait_for() {
    local deadline=$((SECONDS + $1))
    shift

    until "$@"; do
        if (( SECONDS >= deadline )); then
            echo "Timeout: $*" >&2
            return 1
        fi

        sleep 3
    done
}

resources_equal() {
    local actual

    actual="$(
        node_json | jq -cS '
            .status.allocatable
            | with_entries(select(.key | contains("/")))
            | with_entries(select((.value | tonumber) > 0))
        '
    )" || return 1

    [[ "$actual" == "$1" ]]
}

plugin_pods() {
    k get pods -A -o json |
        jq -c --arg node "$NODE" '
            [
                .items[]
                | select(
                    .status.phase != "Succeeded"
                    and .status.phase != "Failed"
                )
                | select(
                    (.spec.nodeName // "") == ""
                    or .spec.nodeName == $node
                )
                | select(
                    any(
                        .spec.volumes[]?;
                        (.hostPath.path // "" | rtrimstr("/"))
                        == "/var/lib/kubelet/device-plugins"
                    )
                )
            ]
        '
}

no_plugin() {
    plugin_pods | jq -e 'length == 0' >/dev/null
}

only_test_plugin() {
    plugin_pods |
        jq -e \
            --arg ns "$NS" \
            --arg release "$RELEASE" \
            --arg node "$NODE" '
                length == 1
                and all(
                    .[];
                    .metadata.namespace == $ns
                    and .spec.nodeName == $node
                    and .metadata.deletionTimestamp == null
                    and any(
                        .metadata.ownerReferences[]?;
                        .kind == "DaemonSet"
                        and .name == $release
                    )
                    and any(
                        .status.conditions[]?;
                        .type == "Ready"
                        and .status == "True"
                    )
                )
            ' >/dev/null
}

no_device_workloads() {
    k get pods -A -o json |
        jq -e --arg node "$NODE" '
            [
                .items[]
                | select(
                    .status.phase != "Succeeded"
                    and .status.phase != "Failed"
                )
                | select(
                    (.spec.nodeName // "") == ""
                    or .spec.nodeName == $node
                )
                | select(
                    any(.spec.resourceClaims[]?; true)
                    or any(
                        (.spec.containers[]?,
                         .spec.initContainers[]?);
                        any(
                            (
                                (.resources.requests // {})
                                + (.resources.limits // {})
                            ) | keys[];
                            contains("/")
                        )
                    )
                )
            ] | length == 0
        ' >/dev/null
}

namespace_clean() {
    local mode=$1
    local objects

    objects="$(
        n get pods,daemonsets,configmaps,secrets,serviceaccounts \
            -o name
    )" || return 1

    if [[ "$mode" == locked ]]; then
        objects="$(
            printf '%s\n' "$objects" |
                sed -E '/^(configmap\/(e2e-state|kube-root-ca.crt)|secret\/e2e-pull|serviceaccount\/default)$/d'
        )"
    else
        objects="$(
            printf '%s\n' "$objects" |
                sed -E '/^(configmap\/kube-root-ca.crt|serviceaccount\/default)$/d'
        )"
    fi

    [[ -z "$objects" ]]
}

diagnostics() {
    local phase=$1

    n get pods,daemonsets -o wide \
        > "$RESULTS/$phase-objects.txt" 2>&1 || true

    n get events \
        > "$RESULTS/$phase-events.txt" 2>&1 || true

    n logs \
        -l "app.kubernetes.io/instance=$RELEASE" \
        --all-containers=true \
        --prefix=true \
        --tail=100 \
        > "$RESULTS/$phase-plugin.log" 2>&1 || true

    node_json |
        jq '.status | {capacity, allocatable}' \
        > "$RESULTS/$phase-node.json" || true
}

remove_release() {
    n delete pods \
        -l "$PREFIX/test=true" \
        --ignore-not-found \
        --wait=true \
        --timeout=120s || return 1

    h uninstall "$RELEASE" \
        --ignore-not-found \
        --wait \
        --timeout 3m || return 1

    wait_for 180 namespace_clean locked || return 1
    wait_for 180 no_plugin || return 1
    wait_for 420 resources_equal '{}' || return 1
}

cleanup() {
    local state uid owner

    state="$(
        n get cm "$LOCK" \
            --ignore-not-found \
            -o jsonpath='{.data.state}'
    )" || return 1

    [[ -n "$state" ]] || return 0

    owner="$(jq -er '.runID' <<< "$state")" || return 1

    if [[ "$owner" != "$RUN_ID" ]]; then
        echo "Lock owned by $owner" >&2
        return 1
    fi

    NODE="$(jq -er '.node' <<< "$state")" || return 1

    uid="$(node_json | jq -er '.metadata.uid')" || return 1

    [[ "$uid" == "$(jq -er '.nodeUID' <<< "$state")" ]] ||
        return 1

    diagnostics cleanup-before

    remove_release || return 1

    n delete secret e2e-pull \
        --ignore-not-found || return 1

    namespace_clean locked || return 1

    diagnostics cleanup-after

    n delete cm "$LOCK" || return 1

    echo "Cleanup PASS"
}

on_exit() {
    local rc=$?

    trap - EXIT INT TERM

    if ! cleanup; then
        echo "Cleanup FAILED; recovery lock retained if possible" >&2
        rc=1
    fi

    exit "$rc"
}

make_values() {
    local mode=$1
    local devices=$2

    jq -n \
        --arg name "$RELEASE" \
        --arg image "$IMAGE" \
        --arg tag "$CI_COMMIT_SHA@$DIGEST" \
        --arg test "$E2E_TEST_IMAGE" \
        --arg runtime "$E2E_RUNTIME_CLASS" \
        --arg host "$HOSTNAME_LABEL" \
        --arg prefix "$PREFIX" \
        --arg mode "$mode" \
        --arg nodeConfig "$NODE_CONFIG" \
        --argjson devices "$devices" '
            (
                "version: v1\n"
                + "flags:\n"
                + "  migStrategy: none\n"
                + "resources:\n"
                + "  discovery:\n"
                + "    strategy: \($mode)\n"
                + "    resourcePrefix: \($prefix)\n"
            ) as $config
            |
            {
                fullnameOverride: $name,

                componentSelectorLabels: {
                    enabled: true
                },

                rbac: {
                    create: false
                },

                mps: {
                    enabled: false
                },

                gfd: {
                    enabled: false
                },

                nfd: {
                    enabled: false
                },

                devicePlugin: {
                    enabled: true
                },

                priorityClassName: "",
                affinity: null,

                image: {
                    repository: $image,
                    tag: $tag,
                    pullPolicy: "IfNotPresent"
                },

                imagePullSecrets: [
                    {name: "e2e-pull"}
                ],

                runtimeClassName: $runtime,

                migStrategy: "none",
                failOnInitError: true,
                deviceDiscoveryStrategy: "nvml",
                deviceIDStrategy: "uuid",
                deviceListStrategy: "envvar",

                nodeSelector: {
                    "kubernetes.io/hostname": $host
                },

                tolerations: [
                    {
                        key: "node-role.kubernetes.io/control-plane",
                        operator: "Exists",
                        effect: "NoSchedule"
                    },
                    {
                        key: "node-role.kubernetes.io/master",
                        operator: "Exists",
                        effect: "NoSchedule"
                    },
                    {
                        key: "nvidia.com/gpu",
                        operator: "Exists",
                        effect: "NoSchedule"
                    }
                ],

                config: {
                    default: "e2e",
                    map: {
                        e2e: $config
                    }
                },

                hardwareTests: {
                    enabled: true,
                    image: $test,
                    devices: $devices
                }
            }
            | if $nodeConfig != ""
              then .config.map[$nodeConfig] = $config
              else .
              end
        ' > "$RESULTS/$mode-values.json"
}

create_pod() {
    local name=$1
    local index=$2
    local hold=$3

    jq \
        --arg name "$name" \
        --arg ns "$NS" \
        --argjson i "$index" \
        --arg hold "$hold" \
        --arg prefix "$PREFIX" '
            {
                apiVersion: "v1",
                kind: "Pod",

                metadata: {
                    name: $name,
                    namespace: $ns,
                    labels: {
                        ($prefix + "/test"): "true"
                    }
                },

                spec: (
                    .spec
                    | {
                        runtimeClassName,
                        nodeSelector,
                        tolerations,
                        imagePullSecrets,
                        automountServiceAccountToken,
                        terminationGracePeriodSeconds,
                        containers
                    }
                    | with_entries(select(.value != null))
                    | .restartPolicy = "Never"
                    | .activeDeadlineSeconds = 900
                    | .containers = (
                        if $i < 0
                        then .containers
                        else [.containers[$i]]
                        end
                        | map(
                            .env += [{
                                name: "HOLD_SECONDS",
                                value: $hold
                            }]
                        )
                    )
                )
            }
        ' "$RESULTS/hook.json" |
        n create -f -
}

holder_ready() {
    local pod names name output

    pod="$(n get pod gpu-holder -o json)" || return 1

    jq -e --arg node "$NODE" '
        .spec.nodeName == $node
        and .status.phase == "Running"
        and any(
            .status.conditions[]?;
            .type == "Ready"
            and .status == "True"
        )
    ' <<< "$pod" >/dev/null || return 1

    names="$(
        jq -er '.spec.containers[].name' <<< "$pod"
    )" || return 1

    while IFS= read -r name; do
        output="$(n logs gpu-holder -c "$name")" || return 1
        grep -Fq "GPU E2E PASS" <<< "$output" || return 1
    done <<< "$names"
}

pending_for() {
    n get pod "$1" -o json |
        jq -e --arg reason "Insufficient $2" '
            (.spec.nodeName // "") == ""
            and .status.phase == "Pending"
            and any(
                .status.conditions[]?;
                .type == "PodScheduled"
                and .status == "False"
                and .reason == "Unschedulable"
                and (.message | contains($reason))
            )
        ' >/dev/null
}

succeeded() {
    n get pod "$1" -o json |
        jq -e --arg node "$NODE" '
            .spec.nodeName == $node
            and .status.phase == "Succeeded"
        ' >/dev/null
}

probe_resource() {
    jq -er --argjson i "$1" '
        .spec.containers[$i].env[]
        | select(.name == "EXPECTED_GPU_RESOURCE")
        | .value
    ' "$RESULTS/hook.json"
}

run_strategy() {
    local mode=$1
    local expected=$2
    local i resource

    echo "========================================"
    echo "Testing registration strategy: $mode"
    echo "========================================"

    no_plugin &&
        resources_equal '{}' &&
        no_device_workloads ||
        die "Unsafe state before install"

    h install "$RELEASE" "$CHART" \
        -f "$RESULTS/$mode-values.json" \
        --wait \
        --timeout 5m

    wait_for 180 only_test_plugin
    wait_for 420 resources_equal "$expected"

    echo "GPU resource registration: PASS"

    h test "$RELEASE" \
        --logs \
        --timeout 6m

    n get pod "$RELEASE-gpu-test" \
        -o json > "$RESULTS/hook.json"

    succeeded "$RELEASE-gpu-test"

    n logs "$RELEASE-gpu-test" \
        --all-containers=true \
        > "$RESULTS/$mode-helm.log"

    n delete pod "$RELEASE-gpu-test" \
        --wait=true \
        --timeout=120s

    echo "Helm GPU allocation test: PASS"

    # Allocate both physical GPUs.

    create_pod gpu-holder -1 600
    wait_for 240 holder_ready

    # Submit additional GPU requests.

    for i in 0 1; do
        create_pod "gpu-probe-$i" "$i" 0
    done

    for i in 0 1; do
        resource="$(probe_resource "$i")"

        wait_for 90 pending_for \
            "gpu-probe-$i" "$resource"
    done

    sleep 10

    holder_ready

    for i in 0 1; do
        resource="$(probe_resource "$i")"
        pending_for "gpu-probe-$i" "$resource"
    done

    echo "Exclusive allocation test: PASS"

    # Release both GPUs and verify resource reclamation.

    n delete pod gpu-holder \
        --wait=true \
        --timeout=120s

    for i in 0 1; do
        wait_for 240 succeeded "gpu-probe-$i"

        n logs "gpu-probe-$i" \
            > "$RESULTS/$mode-probe-$i.log"
    done

    echo "GPU resource reclamation: PASS"

    diagnostics "$mode"

    remove_release

    echo "Strategy $mode: PASS"
}

resolve_digest() (
    HOME="$(mktemp -d)" || exit 1
    export HOME

    trap 'rm -rf "$HOME"' EXIT

    printf '%s' "$NEXUS_PASSWORD" |
        regctl registry login "$REGISTRY_HOST" \
            --user "$NEXUS_USER" \
            --pass-stdin >&2

    regctl image digest \
        "$IMAGE:$CI_COMMIT_SHA" \
        --platform linux/amd64
)

main() {
    [[ "${E2E_MAINTENANCE_APPROVED:-}" == YES ]] ||
        die "Maintenance approval required"

    : "${E2E_NODE:?}"
    : "${E2E_TEST_IMAGE:?}"
    : "${E2E_RUNTIME_CLASS:?}"
    : "${E2E_GPU_A_UUID:?}"
    : "${E2E_GPU_B_UUID:?}"
    : "${IMAGE:?}"
    : "${CI_COMMIT_SHA:?}"
    : "${REGISTRY_HOST:?}"
    : "${NEXUS_USER:?}"
    : "${NEXUS_PASSWORD:?}"
    : "${KUBERNETES_VERSION:?}"

    local pattern='^GPU-[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$'

    [[ "$E2E_GPU_A_UUID" =~ $pattern &&
       "$E2E_GPU_B_UUID" =~ $pattern &&
       "$E2E_GPU_A_UUID" != "$E2E_GPU_B_UUID" ]] ||
        die "Invalid or duplicate GPU UUIDs"

    [[ "$E2E_TEST_IMAGE" == "$REGISTRY_HOST/"* &&
       "$E2E_TEST_IMAGE" =~ @sha256:[0-9a-f]{64}$ ]] ||
        die "Test image must be pinned in Nexus"

    [[ "$CI_COMMIT_SHA" =~ ^[0-9a-f]{40}$ &&
       "$IMAGE" == "$REGISTRY_HOST/"* ]] ||
        die "Invalid build reference"

    k version -o json |
        jq -e --arg v "v$KUBERNETES_VERSION" '
            .serverVersion.gitVersion == $v
            and .clientVersion.gitVersion == $v
        ' >/dev/null

    k get runtimeclass "$E2E_RUNTIME_CLASS" >/dev/null

    local node uid model uuid expected mode devices

    node="$(node_json)"

    jq -e '
        .spec.unschedulable != true
        and .status.nodeInfo.architecture == "amd64"
        and .status.nodeInfo.operatingSystem == "linux"
        and any(
            .status.conditions[]?;
            .type == "Ready" and .status == "True"
        )
    ' <<< "$node" >/dev/null

    HOSTNAME_LABEL="$(
        jq -er '
            .metadata.labels["kubernetes.io/hostname"]
            | select(length > 0)
        ' <<< "$node"
    )"

    NODE_CONFIG="$(
        jq -r '
            .metadata.labels["nvidia.com/device-plugin.config"] // ""
        ' <<< "$node"
    )"

    uid="$(jq -er '.metadata.uid' <<< "$node")"

    k get nodes \
        -l "kubernetes.io/hostname=$HOSTNAME_LABEL" \
        -o json |
        jq -e --arg node "$NODE" '
            .items
            | length == 1
              and .[0].metadata.name == $node
        ' >/dev/null

    namespace_clean unlocked ||
        die "E2E namespace not empty"

    no_plugin &&
        resources_equal '{}' &&
        no_device_workloads ||
        die "Existing GPU allocation or plugin detected"

    DIGEST="$(resolve_digest)"

    [[ "$DIGEST" =~ ^sha256:[0-9a-f]{64}$ ]] ||
        die "Invalid image digest"

    echo "Testing $IMAGE:$CI_COMMIT_SHA@$DIGEST"

    model="$(
        jq -nc \
            --arg prefix "$PREFIX" \
            --arg a "${E2E_GPU_A_MODEL:-rtx-3060-ti}" \
            --arg b "${E2E_GPU_B_MODEL:-gtx-1660-super}" \
            --arg ua "$E2E_GPU_A_UUID" \
            --arg ub "$E2E_GPU_B_UUID" '
                {
                    ($prefix + "/" + $a): $ua,
                    ($prefix + "/" + $b): $ub
                }
            '
    )"

    uuid="$(
        jq -nc \
            --arg prefix "$PREFIX" \
            --arg a "$E2E_GPU_A_UUID" \
            --arg b "$E2E_GPU_B_UUID" '
                {
                    ($prefix + "/" + ($a | ascii_downcase)): $a,
                    ($prefix + "/" + ($b | ascii_downcase)): $b
                }
            '
    )"

    for mode in model uuid; do
        devices=$model
        [[ "$mode" != uuid ]] || devices=$uuid

        jq -e 'length == 2' <<< "$devices" >/dev/null

        make_values "$mode" "$devices"

        h lint "$CHART" \
            --strict \
            -f "$RESULTS/$mode-values.json"

        h template "$RELEASE" "$CHART" \
            -f "$RESULTS/$mode-values.json" \
            --show-only templates/daemonset-device-plugin.yml \
            > "$RESULTS/$mode-daemonset.yaml"

        h template "$RELEASE" "$CHART" \
            -f "$RESULTS/$mode-values.json" \
            > "$RESULTS/$mode-rendered.yaml"

        if grep -Eq \
            '^kind: (ClusterRole|ClusterRoleBinding|Namespace|CustomResourceDefinition)$' \
            "$RESULTS/$mode-rendered.yaml"; then

            die "Unexpected cluster-scoped manifest"
        fi
    done

    # Acquire a persistent execution lock before deployment.

    jq -nc \
        --arg run "$RUN_ID" \
        --arg node "$NODE" \
        --arg uid "$uid" '
            {
                runID: $run,
                node: $node,
                nodeUID: $uid
            }
        ' > "$RESULTS/state.json"

    n create cm "$LOCK" \
        --from-file=state="$RESULTS/state.json"

    trap on_exit EXIT
    trap 'exit 130' INT
    trap 'exit 143' TERM

    # Provision a temporary image pull secret.

    jq -n --arg ns "$NS" '
        {
            apiVersion: "v1",
            kind: "Secret",
            metadata: {
                name: "e2e-pull",
                namespace: $ns
            },
            type: "kubernetes.io/dockerconfigjson",
            stringData: {
                ".dockerconfigjson": (
                    {
                        auths: {
                            (env.REGISTRY_HOST): {
                                auth: (
                                    (
                                        env.NEXUS_USER
                                        + ":"
                                        + env.NEXUS_PASSWORD
                                    ) | @base64
                                )
                            }
                        }
                    } | tojson
                )
            }
        }
    ' | n create -f -

    for mode in model uuid; do
        devices=$model
        [[ "$mode" != uuid ]] || devices=$uuid

        expected="$(
            jq -cS 'map_values("1")' <<< "$devices"
        )"

        run_strategy "$mode" "$expected"
    done

    echo "All hardware E2E tests passed"
}

[[ "$RUN_ID" =~ ^[0-9]+$ ]] ||
    die "Missing or invalid run ID"

case "${1:-run}" in
    run)
        main
        ;;
    cleanup)
        cleanup
        ;;
    *)
        die "Usage: run.sh {run|cleanup}"
        ;;
esac