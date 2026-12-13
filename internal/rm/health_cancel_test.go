// SPDX-License-Identifier: Apache-2.0

package rm

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestReportUnhealthyCancellation(t *testing.T) {
	stop := make(chan any)
	unhealthy := make(chan *Device)
	result := make(chan bool, 1)

	close(stop)

	go func() {
		result <- reportUnhealthy(stop, unhealthy, &Device{})
	}()

	select {
	case reported := <-result:
		require.False(t, reported)

	case <-time.After(5 * time.Second):
		t.Fatal("health event blocked after cancellation")
	}
}

func TestReportUnhealthyDelivery(t *testing.T) {
	stop := make(chan any)
	defer close(stop)

	unhealthy := make(chan *Device, 1)
	device := &Device{}

	require.True(t, reportUnhealthy(stop, unhealthy, device))

	select {
	case actual := <-unhealthy:
		require.Same(t, device, actual)

	default:
		t.Fatal("health event was not delivered")
	}
}
