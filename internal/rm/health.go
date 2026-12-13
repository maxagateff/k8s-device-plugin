/*
 * Copyright (c) 2019-2022, NVIDIA CORPORATION.  All rights reserved.
 *
 * Licensed under the Apache License, Version 2.0 (the "License");
 * you may not use this file except in compliance with the License.
 * You may obtain a copy of the License at
 *
 *     http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing, software
 * distributed under the License is distributed on an "AS IS" BASIS,
 * WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
 * See the License for the specific language governing permissions and
 * limitations under the License.
 */

package rm

import (
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/NVIDIA/go-nvml/pkg/nvml"
	"k8s.io/klog/v2"

	spec "github.com/maxagateff/k8s-device-plugin/api/config/v1"
)

const (
	// envDisableHealthChecks defines the environment variable used to disable
	// health checks. The values "all" and "xids" disable all XID checks.
	// Individual XIDs can be disabled using a comma-separated list.
	envDisableHealthChecks = "DP_DISABLE_HEALTHCHECKS"

	// envEnableHealthChecks defines the environment variable used to explicitly
	// enable XIDs, overriding disabled XIDs.
	envEnableHealthChecks = "DP_ENABLE_HEALTHCHECKS"
)

type placedDevice struct {
	parentUUID string
	device     *Device
}

func groupByParent(devices []placedDevice) map[string][]*Device {
	grouped := make(map[string][]*Device)

	for _, d := range devices {
		grouped[d.parentUUID] = append(grouped[d.parentUUID], d.device)
	}

	return grouped
}

func matchesMigEvent(deviceGI, deviceCI, eventGI, eventCI uint32) bool {
	giMatches := eventGI == nvml.GPU_INSTANCE_ID_ANY || deviceGI == eventGI
	ciMatches := eventCI == nvml.COMPUTE_INSTANCE_ID_ANY || deviceCI == eventCI

	return giMatches && ciMatches
}

// reportUnhealthy publishes a health event unless monitoring has stopped.
func reportUnhealthy(stop <-chan any, unhealthy chan<- *Device, device *Device) bool {
	select {
	case <-stop:
		return false
	case unhealthy <- device:
		return true
	}
}

// checkHealth performs health checks on a set of devices, writing any
// unhealthy devices to the unhealthy channel.
func (r *nvmlResourceManager) checkHealth(stop <-chan any, devices Devices, unhealthy chan<- *Device) error {
	xids := getDisabledHealthCheckXids()

	if xids.IsAllDisabled() {
		return nil
	}

	ret := r.nvml.Init()
	if ret != nvml.SUCCESS {
		discovery, err := r.config.Resources.Discovery.Resolve()
		if err != nil {
			return err
		}

		if discovery.Strategy != spec.ResourceRegistrationStrategyGeneric ||
			(r.config.Flags.FailOnInitError != nil &&
				*r.config.Flags.FailOnInitError) {
			return fmt.Errorf("failed to initialize NVML: %v", ret)
		}

		return nil
	}

	defer func() {
		ret := r.nvml.Shutdown()
		if ret != nvml.SUCCESS {
			klog.Infof("Error shutting down NVML: %v", ret)
		}
	}()

	klog.Infof("Ignoring the following XIDs for health checks: %v", xids)

	eventSet, ret := r.nvml.EventSetCreate()
	if ret != nvml.SUCCESS {
		return fmt.Errorf("failed to create event set: %v", ret)
	}

	defer func() {
		_ = eventSet.Free()
	}()

	placedDevices := make([]placedDevice, 0, len(devices))
	deviceIDToGiMap := make(map[string]uint32)
	deviceIDToCiMap := make(map[string]uint32)

	eventMask := uint64(
		nvml.EventTypeXidCriticalError |
			nvml.EventTypeDoubleBitEccError |
			nvml.EventTypeSingleBitEccError,
	)

	for _, d := range devices {
		uuid, gi, ci, err := r.getDevicePlacement(d)
		if err != nil {
			klog.Warningf(
				"Could not determine device placement for %v: %v; marking it unhealthy",
				d.ID, err,
			)

			if !reportUnhealthy(stop, unhealthy, d) {
				return nil
			}

			continue
		}

		deviceIDToGiMap[d.ID] = gi
		deviceIDToCiMap[d.ID] = ci

		placedDevices = append(placedDevices, placedDevice{
			parentUUID: uuid,
			device:     d,
		})
	}

	parentToDeviceMap := groupByParent(placedDevices)

	for parentUUID, subdevices := range parentToDeviceMap {
		gpu, ret := r.nvml.DeviceGetHandleByUUID(parentUUID)
		if ret != nvml.SUCCESS {
			klog.Infof(
				"Unable to get device handle for UUID %v: %v; marking it unhealthy",
				parentUUID, ret,
			)

			for _, d := range subdevices {
				if !reportUnhealthy(stop, unhealthy, d) {
					return nil
				}
			}

			continue
		}

		supportedEvents, ret := gpu.GetSupportedEventTypes()
		if ret != nvml.SUCCESS {
			klog.Infof(
				"Unable to determine supported events for %v: %v; marking it unhealthy",
				parentUUID, ret,
			)

			for _, d := range subdevices {
				if !reportUnhealthy(stop, unhealthy, d) {
					return nil
				}
			}

			continue
		}

		ret = gpu.RegisterEvents(eventMask&supportedEvents, eventSet)

		switch {
		case ret == nvml.ERROR_NOT_SUPPORTED:
			klog.Warningf(
				"Device %v is too old to support health checking",
				parentUUID,
			)

		case ret != nvml.SUCCESS:
			klog.Infof(
				"Marking device %v as unhealthy: %v",
				parentUUID, ret,
			)

			for _, d := range subdevices {
				if !reportUnhealthy(stop, unhealthy, d) {
					return nil
				}
			}
		}
	}

	for {
		select {
		case <-stop:
			return nil
		default:
		}

		e, ret := eventSet.Wait(5000)

		if ret == nvml.ERROR_TIMEOUT {
			continue
		}

		if ret != nvml.SUCCESS {
			klog.Infof(
				"Error waiting for event: %v; marking all devices unhealthy",
				ret,
			)

			for _, d := range devices {
				if !reportUnhealthy(stop, unhealthy, d) {
					return nil
				}
			}

			continue
		}

		if e.EventType != nvml.EventTypeXidCriticalError {
			klog.Infof(
				"Skipping non-nvmlEventTypeXidCriticalError event: %+v",
				e,
			)

			continue
		}

		if xids.IsDisabled(e.EventData) {
			klog.Infof("Skipping event %+v", e)
			continue
		}

		klog.Infof("Processing event %+v", e)

		eventUUID, ret := e.Device.GetUUID()
		if ret != nvml.SUCCESS {
			// If the device UUID cannot be determined reliably,
			// mark all devices as unhealthy.
			klog.Infof(
				"Failed to determine UUID for event %v: %v; marking all devices unhealthy",
				e, ret,
			)

			for _, d := range devices {
				if !reportUnhealthy(stop, unhealthy, d) {
					return nil
				}
			}

			continue
		}

		ds, exists := parentToDeviceMap[eventUUID]
		if !exists {
			klog.Infof(
				"Ignoring event for unexpected device: %v",
				eventUUID,
			)

			continue
		}

		for _, d := range ds {
			if d.IsMigDevice() {
				gi := deviceIDToGiMap[d.ID]
				ci := deviceIDToCiMap[d.ID]

				if !matchesMigEvent(
					gi,
					ci,
					e.GpuInstanceId,
					e.ComputeInstanceId,
				) {
					continue
				}

				klog.Infof(
					"Event for MIG device %v (gi=%v, ci=%v)",
					d.ID, gi, ci,
				)
			}

			klog.Infof(
				"XidCriticalError: Xid=%d on Device=%s; marking device unhealthy",
				e.EventData, d.ID,
			)

			if !reportUnhealthy(stop, unhealthy, d) {
				return nil
			}
		}
	}
}

const allXIDs = 0

// disabledXIDs stores explicitly disabled XIDs.
// The special XID allXIDs indicates that all XIDs are disabled,
// while allowing individual XIDs to be explicitly enabled.
type disabledXIDs map[uint64]bool

// IsAllDisabled returns whether all XID-based health checks are disabled.
func (h disabledXIDs) IsAllDisabled() bool {
	if allDisabled, ok := h[allXIDs]; !ok || !allDisabled {
		return false
	}

	// Explicitly enabled XIDs must still be checked even when
	// all other XIDs are disabled.
	for xid, disabled := range h {
		if xid != allXIDs && !disabled {
			return false
		}
	}

	return true
}

// IsDisabled returns whether the specified XID is disabled.
func (h disabledXIDs) IsDisabled(xid uint64) bool {
	// Handle the case where all XIDs are explicitly enabled.
	if explicitAll, ok := h[allXIDs]; ok && !explicitAll {
		return false
	}

	// Handle explicitly enabled or disabled XIDs.
	if disabled, ok := h[xid]; ok {
		return disabled
	}

	// An unspecified XID inherits the global disabled state.
	return h[allXIDs]
}

// getDisabledHealthCheckXids returns the XIDs that should be ignored.
// Explicitly enabled XIDs take precedence over explicitly or implicitly
// disabled XIDs.
func getDisabledHealthCheckXids() disabledXIDs {
	disabled := newHealthCheckXIDs(
		strings.Split(
			strings.ToLower(os.Getenv(envDisableHealthChecks)),
			",",
		)...,
	)

	enabled := newHealthCheckXIDs(
		strings.Split(
			strings.ToLower(os.Getenv(envEnableHealthChecks)),
			",",
		)...,
	)

	// Application errors that should not mark the GPU unhealthy.
	// https://docs.nvidia.com/deploy/xid-errors/latest/analyzing-xid-catalog.html
	ignoredXids := []uint64{
		13, // Graphics Engine Exception
		31, // GPU memory page fault
		32, // PBDMA Error
		43, // GPU stopped processing
		45, // Preemptive cleanup due to previous errors
		68, // Video processor exception
		69, // Graphics Engine Class Error
	}

	for _, ignored := range ignoredXids {
		disabled[ignored] = true
	}

	for xid := range enabled {
		disabled[xid] = false
	}

	return disabled
}

// newHealthCheckXIDs converts a list of XIDs into a disabledXIDs map.
// The special values "all" and "xids" match all XIDs.
// Invalid values are ignored.
func newHealthCheckXIDs(xids ...string) disabledXIDs {
	output := make(disabledXIDs)

	for _, xid := range xids {
		trimmed := strings.TrimSpace(xid)

		if trimmed == "all" || trimmed == "xids" {
			return disabledXIDs{allXIDs: true}
		}

		if trimmed == "" {
			continue
		}

		id, err := strconv.ParseUint(trimmed, 10, 64)
		if err != nil {
			klog.Infof(
				"Ignoring malformed XID value %v: %v",
				trimmed, err,
			)

			continue
		}

		output[id] = true
	}

	return output
}

// getDevicePlacement returns the placement of the specified device.
// MIG device placement consists of the parent UUID, GI, and CI.
// Full devices return their UUID and 0xFFFFFFFF for both instance IDs.
func (r *nvmlResourceManager) getDevicePlacement(d *Device) (string, uint32, uint32, error) {
	if !d.IsMigDevice() {
		return d.GetUUID(), 0xFFFFFFFF, 0xFFFFFFFF, nil
	}

	return r.getMigDeviceParts(d)
}

// getMigDeviceParts returns the parent UUID, GPU instance ID,
// and compute instance ID of a MIG device.
func (r *nvmlResourceManager) getMigDeviceParts(d *Device) (string, uint32, uint32, error) {
	if !d.IsMigDevice() {
		return "", 0, 0, fmt.Errorf("cannot get GI and CI of full device")
	}

	uuid := d.GetUUID()

	// Older driver versions may not support looking up MIG devices by UUID.
	mig, ret := r.nvml.DeviceGetHandleByUUID(uuid)
	if ret != nvml.SUCCESS {
		// Fall back to the legacy MIG-GPU-<parent-uuid>/<gi>/<ci> format.
		// Modern opaque MIG UUIDs do not contain placement information.
		parentUUID, gi, ci, err := parseMigDeviceUUID(uuid)
		if err != nil {
			return "", 0, 0, fmt.Errorf(
				"failed to get MIG device handle for %s: %s; %w",
				uuid, nvml.ErrorString(ret), err,
			)
		}

		return parentUUID, gi, ci, nil
	}

	parentHandle, ret := mig.GetDeviceHandleFromMigDeviceHandle()
	if ret != nvml.SUCCESS {
		return "", 0, 0, fmt.Errorf(
			"failed to get parent device handle: %v",
			ret,
		)
	}

	parentUUID, ret := parentHandle.GetUUID()
	if ret != nvml.SUCCESS {
		return "", 0, 0, fmt.Errorf(
			"failed to get parent UUID: %v",
			ret,
		)
	}

	gi, ret := mig.GetGpuInstanceId()
	if ret != nvml.SUCCESS {
		return "", 0, 0, fmt.Errorf(
			"failed to get GPU Instance ID: %v",
			ret,
		)
	}

	ci, ret := mig.GetComputeInstanceId()
	if ret != nvml.SUCCESS {
		return "", 0, 0, fmt.Errorf(
			"failed to get Compute Instance ID: %v",
			ret,
		)
	}

	//nolint:gosec // NVML instance IDs are within the valid uint32 range.
	return parentUUID, uint32(gi), uint32(ci), nil
}

// parseMigDeviceUUID extracts the parent UUID, GI, and CI
// from a legacy MIG device UUID.
func parseMigDeviceUUID(mig string) (string, uint32, uint32, error) {
	tokens := strings.SplitN(mig, "-", 2)

	if len(tokens) != 2 || tokens[0] != "MIG" {
		return "", 0, 0, fmt.Errorf("unable to parse UUID as MIG device")
	}

	tokens = strings.SplitN(tokens[1], "/", 3)

	if len(tokens) != 3 || !strings.HasPrefix(tokens[0], "GPU-") {
		return "", 0, 0, fmt.Errorf("unable to parse UUID as MIG device")
	}

	gi, err := toUint32(tokens[1])
	if err != nil {
		return "", 0, 0, fmt.Errorf("unable to parse UUID as MIG device")
	}

	ci, err := toUint32(tokens[2])
	if err != nil {
		return "", 0, 0, fmt.Errorf("unable to parse UUID as MIG device")
	}

	return tokens[0], gi, ci, nil
}

func toUint32(s string) (uint32, error) {
	u, err := strconv.ParseUint(s, 10, 32)
	if err != nil {
		return 0, err
	}

	//nolint:gosec // Parsing with a 32-bit size prevents overflow.
	return uint32(u), nil
}
