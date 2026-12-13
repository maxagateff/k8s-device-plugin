// SPDX-License-Identifier: Apache-2.0

package plugin

import (
	"sync"

	"google.golang.org/protobuf/proto"
	"k8s.io/klog/v2"
	pluginapi "k8s.io/kubelet/pkg/apis/deviceplugin/v1beta1"
)

type deviceHealthState struct {
	mu        sync.Mutex
	unhealthy map[string]struct{}
	changed   chan struct{}
}

func newDeviceHealthState() *deviceHealthState {
	return &deviceHealthState{
		unhealthy: make(map[string]struct{}),
		changed:   make(chan struct{}),
	}
}

func (s *deviceHealthState) markUnhealthy(ids ...string) {
	s.mu.Lock()
	defer s.mu.Unlock()

	changed := false

	for _, id := range ids {
		if _, exists := s.unhealthy[id]; exists {
			continue
		}

		s.unhealthy[id] = struct{}{}
		changed = true
	}

	if changed {
		close(s.changed)
		s.changed = make(chan struct{})
	}
}

func (s *deviceHealthState) snapshot(
	devices []*pluginapi.Device,
) ([]*pluginapi.Device, <-chan struct{}) {
	s.mu.Lock()
	defer s.mu.Unlock()

	result := make([]*pluginapi.Device, 0, len(devices))

	for _, device := range devices {
		cloned := proto.CloneOf(device)

		if _, exists := s.unhealthy[device.ID]; exists {
			cloned.Health = pluginapi.Unhealthy
		}

		result = append(result, cloned)
	}

	return result, s.changed
}

func (s *deviceHealthState) unhealthyDevice(ids []string) (string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	for _, id := range ids {
		if _, exists := s.unhealthy[id]; exists {
			return id, true
		}
	}

	return "", false
}

func (plugin *nvidiaDevicePlugin) startHealthMonitoring(failClosed bool) {
	stop := plugin.stop
	events := plugin.health
	state := plugin.healthState
	manager := plugin.rm

	done := make(chan struct{})
	plugin.healthDone = done

	go func() {
		defer close(events)

		if err := manager.CheckHealth(stop, events); err != nil {
			klog.Errorf(
				"Health monitoring failed for %q: %v",
				manager.Resource(), err,
			)

			if failClosed {
				state.markUnhealthy(manager.Devices().GetIDs()...)
			}
		}
	}()

	go func() {
		defer close(done)

		for device := range events {
			if device == nil {
				continue
			}

			state.markUnhealthy(device.ID)

			klog.Infof(
				"Device %s for resource %q marked unhealthy",
				device.ID, manager.Resource(),
			)
		}
	}()
}
