/*
 * Copyright (c) 2019, NVIDIA CORPORATION.  All rights reserved.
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

package plugin

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"os"
	"path"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	cdiapi "tags.cncf.io/container-device-interface/pkg/cdi"

	spec "github.com/maxagateff/k8s-device-plugin/api/config/v1"
	"github.com/maxagateff/k8s-device-plugin/internal/cdi"
	"github.com/maxagateff/k8s-device-plugin/internal/imex"
	"github.com/maxagateff/k8s-device-plugin/internal/rm"

	"github.com/google/uuid"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"

	"k8s.io/klog/v2"
	pluginapi "k8s.io/kubelet/pkg/apis/deviceplugin/v1beta1"
)

const (
	deviceListEnvVar                          = "NVIDIA_VISIBLE_DEVICES"
	deviceListAsVolumeMountsHostPath          = "/dev/null"
	deviceListAsVolumeMountsContainerPathRoot = "/var/run/nvidia-container-devices"

	// Random bytes of session ID which is hex-encoded in socket names
	sessionIDBytes = 4

	// Maximum Linux Unix domain socket pathname length, excluding the null byte.
	maxUnixSocketPathBytes = 107

	// Number of SHA-256 bytes used in extended resource socket names.
	resourceSocketHashBytes = 16
)

// nvidiaDevicePlugin implements the Kubernetes device plugin API
type nvidiaDevicePlugin struct {
	pluginapi.UnimplementedDevicePluginServer
	ctx                  context.Context
	rm                   rm.ResourceManager
	config               *spec.Config
	deviceListStrategies spec.DeviceListStrategies

	cdiHandler          cdi.Interface
	cdiAnnotationPrefix string

	socket      string
	server      *grpc.Server
	serveDone   chan struct{}
	health      chan *rm.Device
	healthState *deviceHealthState
	healthDone  chan struct{}
	stop        chan any

	imexChannels imex.Channels

	mps mpsOptions
}

func (plugin *nvidiaDevicePlugin) initialize() {
	plugin.server = grpc.NewServer(grpc.WaitForHandlers(true))
	plugin.health = make(chan *rm.Device)
	plugin.stop = make(chan any)
	plugin.healthState = newDeviceHealthState()
	plugin.healthDone = nil
	plugin.serveDone = nil
}

// start
// devicePluginForResource creates a device plugin for the specified resource.
func (o *options) devicePluginForResource(ctx context.Context, resourceManager rm.ResourceManager) (Interface, error) {
	mpsOptions, err := o.getMPSOptions(resourceManager)
	if err != nil {
		return nil, err
	}

	plugin := nvidiaDevicePlugin{
		ctx:                  ctx,
		rm:                   resourceManager,
		config:               o.config,
		deviceListStrategies: o.deviceListStrategies,

		cdiHandler:          o.cdiHandler,
		cdiAnnotationPrefix: *o.config.Flags.Plugin.CDIAnnotationPrefix,

		imexChannels: o.imexChannels,

		mps: mpsOptions,

		socket: getPluginSocketPath(resourceManager.Resource(), o.sessionID),
		// These will be reinitialized every
		// time the plugin server is restarted.
		server: nil,
		health: nil,
		stop:   nil,
	}
	return &plugin, nil
}

// Returns a random session ID shared by sockets of all plugins started together
func newSessionID() (string, error) {
	b := make([]byte, sessionIDBytes)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("failed to generate session ID: %w", err)
	}
	return hex.EncodeToString(b), nil
}

// getPluginSocketPath returns the socket to use for the specified resource.
func getPluginSocketPath(resource spec.ResourceName, sessionID string) string {
	return filepath.Join(pluginapi.DevicePluginPath, getPluginName(resource)+"-"+sessionID) + ".sock"
}

// getPluginName returns a deterministic socket name for a resource.
// Existing NVIDIA socket names are preserved when they fit within the
// Unix domain socket pathname limit.
func getPluginName(resource spec.ResourceName) string {
	prefix, name := resource.Split()

	legacyName := "nvidia-" + name
	suffixLength := 1 + 2*sessionIDBytes + len(".sock")
	pathLength := len(filepath.Join(pluginapi.DevicePluginPath, legacyName)) + suffixLength

	if prefix == spec.ResourceNamePrefix && pathLength <= maxUnixSocketPathBytes {
		return legacyName
	}

	digest := sha256.Sum256([]byte(resource))
	return "nvidia.ext-" + hex.EncodeToString(digest[:resourceSocketHashBytes])
}

// removeStaleSockets removes sockets from earlier sessions of this plugin that
// have no listener; for example after a crash.
func (plugin *nvidiaDevicePlugin) removeStaleSockets() {
	dir := filepath.Dir(plugin.socket)
	pluginName := getPluginName(plugin.rm.Resource())
	pattern := filepath.Join(dir, pluginName+"-"+strings.Repeat("?", 2*sessionIDBytes)+".sock")
	matches, err := filepath.Glob(pattern)
	if err != nil {
		klog.Warningf("Failed to search for stale sockets matching %s: %v", pattern, err)
		return
	}
	for _, socket := range matches {
		if !isStaleSocket(socket) {
			continue
		}
		if err := os.Remove(socket); err != nil && !os.IsNotExist(err) {
			klog.Warningf("Failed to remove stale socket %s: %v", socket, err)
			continue
		}
		klog.Infof("Removed stale socket %s", socket)
	}
}

// Verifies if a socket is stale: if nothing is listening on the socket
func isStaleSocket(socket string) bool {
	info, err := os.Lstat(socket)
	if err != nil || info.Mode()&os.ModeSocket == 0 {
		return false
	}

	conn, err := net.DialTimeout("unix", socket, time.Second)
	if err == nil {
		conn.Close()
		return false
	}

	return errors.Is(err, syscall.ECONNREFUSED)
}
func (plugin *nvidiaDevicePlugin) cleanup() {
	if plugin == nil || plugin.server == nil {
		return
	}

	close(plugin.stop)

	plugin.server.Stop()

	if plugin.serveDone != nil {
		<-plugin.serveDone
	}

	if plugin.healthDone != nil {
		<-plugin.healthDone
	}

	plugin.server = nil
	plugin.health = nil
	plugin.stop = nil
	plugin.healthState = nil
	plugin.healthDone = nil
	plugin.serveDone = nil
}

// Devices returns the full set of devices associated with the plugin.
func (plugin *nvidiaDevicePlugin) Devices() rm.Devices {
	return plugin.rm.Devices()
}

// Start starts the gRPC server, registers the device plugin with the Kubelet,
// and starts the device healthchecks.
// Start starts the gRPC server, registers the device plugin with kubelet,
// and starts device health monitoring.
func (plugin *nvidiaDevicePlugin) Start(kubeletSocket string) error {
	if plugin.server != nil {
		return fmt.Errorf("device plugin is already initialized")
	}

	discovery, err := plugin.config.Resources.Discovery.Resolve()
	if err != nil {
		return err
	}

	if err := plugin.mps.waitForDaemon(); err != nil {
		return fmt.Errorf("error waiting for MPS daemon: %w", err)
	}

	plugin.initialize()

	if err := plugin.Serve(); err != nil {
		plugin.cleanup()
		return fmt.Errorf("could not start device plugin for %q: %w", plugin.rm.Resource(), err)
	}

	klog.Infof("Starting to serve %q on %s", plugin.rm.Resource(), plugin.socket)
	failClosed := discovery.Strategy != spec.ResourceRegistrationStrategyGeneric

	plugin.startHealthMonitoring(failClosed)

	if err := plugin.Register(kubeletSocket); err != nil {
		return errors.Join(fmt.Errorf("could not register device plugin: %w", err), plugin.Stop())
	}
	klog.Infof("Registered device plugin for %q with kubelet", plugin.rm.Resource())
	return nil
}

// Stop stops the gRPC server and releases session resources.
func (plugin *nvidiaDevicePlugin) Stop() error {
	if plugin == nil || plugin.server == nil {
		return nil
	}
	klog.Infof("Stopping to serve %q on %s", plugin.rm.Resource(), plugin.socket)
	plugin.cleanup()
	if err := os.Remove(plugin.socket); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("failed to remove device plugin socket %q: %w", plugin.socket, err)
	}
	return nil
}

// Serve starts the gRPC server of the device plugin.
func (plugin *nvidiaDevicePlugin) Serve() error {
	plugin.removeStaleSockets()

	socket, err := net.Listen("unix", plugin.socket)
	if err != nil {
		return err
	}

	server := plugin.server
	stop := plugin.stop
	resourceName := plugin.rm.Resource()

	done := make(chan struct{})
	plugin.serveDone = done

	pluginapi.RegisterDevicePluginServer(server, plugin)

	go func() {
		defer close(done)
		klog.Infof("Starting gRPC server for %q", resourceName)
		err := server.Serve(socket)
		if err == nil || errors.Is(err, grpc.ErrServerStopped) {
			return
		}

		select {
		case <-stop:
			return
		default:
		}
		klog.Fatalf("gRPC server for %q terminated unexpectedly: %v", resourceName, err)
	}()
	conn, err := plugin.dial(plugin.socket, 5*time.Second)
	if err != nil {
		return err
	}
	return conn.Close()
}

// Register registers the device plugin for the given resourceName with Kubelet.
func (plugin *nvidiaDevicePlugin) Register(kubeletSocket string) error {
	if kubeletSocket == "" {
		klog.Info("Skipping registration with Kubelet")
		return nil
	}

	conn, err := plugin.dial(kubeletSocket, 5*time.Second)
	if err != nil {
		return err
	}
	defer conn.Close()

	client := pluginapi.NewRegistrationClient(conn)
	reqt := &pluginapi.RegisterRequest{
		Version:      pluginapi.Version,
		Endpoint:     path.Base(plugin.socket),
		ResourceName: string(plugin.rm.Resource()),
		Options: &pluginapi.DevicePluginOptions{
			GetPreferredAllocationAvailable: true,
		},
	}
	ctx, cancel := context.WithTimeout(plugin.ctx, 5*time.Second)
	defer cancel()
	_, err = client.Register(ctx, reqt)

	if err != nil {
		return err
	}
	return nil
}

// GetDevicePluginOptions returns the values of the optional settings for this plugin
func (plugin *nvidiaDevicePlugin) GetDevicePluginOptions(context.Context, *pluginapi.Empty) (*pluginapi.DevicePluginOptions, error) {
	options := &pluginapi.DevicePluginOptions{
		GetPreferredAllocationAvailable: true,
	}
	return options, nil
}

// ListAndWatch publishes device inventory and health updates to kubelet.
func (plugin *nvidiaDevicePlugin) ListAndWatch(_ *pluginapi.Empty, stream pluginapi.DevicePlugin_ListAndWatchServer) error {
	state := plugin.healthState
	stop := plugin.stop

	for {
		devices, changed := state.snapshot(plugin.apiDevices())
		if err := stream.Send(&pluginapi.ListAndWatchResponse{
			Devices: devices,
		}); err != nil {
			return err
		}
		select {
		case <-stop:
			return nil
		case <-stream.Context().Done():
			return stream.Context().Err()
		case <-changed:
		}
	}
}

// GetPreferredAllocation returns the preferred allocation from the set of devices specified in the request
func (plugin *nvidiaDevicePlugin) GetPreferredAllocation(ctx context.Context, r *pluginapi.PreferredAllocationRequest) (*pluginapi.PreferredAllocationResponse, error) {
	response := &pluginapi.PreferredAllocationResponse{}
	for _, req := range r.ContainerRequests {
		devices, err := plugin.rm.GetPreferredAllocation(req.AvailableDeviceIDs, req.MustIncludeDeviceIDs, int(req.AllocationSize))
		if err != nil {
			return nil, fmt.Errorf("error getting list of preferred allocation devices: %v", err)
		}

		resp := &pluginapi.ContainerPreferredAllocationResponse{
			DeviceIDs: devices,
		}

		response.ContainerResponses = append(response.ContainerResponses, resp)
	}
	return response, nil
}

// Allocate returns a list of devices.
func (plugin *nvidiaDevicePlugin) Allocate(ctx context.Context, reqs *pluginapi.AllocateRequest) (*pluginapi.AllocateResponse, error) {
	responses := pluginapi.AllocateResponse{}

	for _, req := range reqs.ContainerRequests {
		if err := plugin.rm.ValidateRequest(req.DevicesIds); err != nil {
			return nil, fmt.Errorf("invalid allocation request for %q: %w", plugin.rm.Resource(), err)
		}

		if plugin.healthState != nil {
			id, unhealthy := plugin.healthState.unhealthyDevice(req.DevicesIds)

			if unhealthy {
				return nil, fmt.Errorf("cannot allocate unhealthy device %q", id)
			}
		}

		response, err := plugin.getAllocateResponse(req.DevicesIds)
		if err != nil {
			return nil, fmt.Errorf("failed to get allocate response: %w", err)
		}
		responses.ContainerResponses = append(responses.ContainerResponses, response)
	}
	return &responses, nil
}

func (plugin *nvidiaDevicePlugin) getAllocateResponse(requestIds []string) (*pluginapi.ContainerAllocateResponse, error) {
	deviceIDs := plugin.uniqueDeviceIDsFromAnnotatedDeviceIDs(requestIds)

	// Create an empty response that will be updated as required below.
	response := &pluginapi.ContainerAllocateResponse{
		Envs: make(map[string]string),
	}
	if plugin.deviceListStrategies.AnyCDIEnabled() {
		responseID := uuid.New().String()
		if err := plugin.updateResponseForCDI(response, responseID, deviceIDs...); err != nil {
			return nil, fmt.Errorf("failed to get allocate response for CDI: %v", err)
		}
	}
	if plugin.mps.enabled {
		plugin.updateResponseForMPS(response)
	}

	if plugin.config.Flags.GDRCopyEnabled != nil && *plugin.config.Flags.GDRCopyEnabled {
		response.Envs["NVIDIA_GDRCOPY"] = "enabled"
	}
	if plugin.config.Flags.GDSEnabled != nil && *plugin.config.Flags.GDSEnabled {
		response.Envs["NVIDIA_GDS"] = "enabled"
	}
	if plugin.config.Flags.MOFEDEnabled != nil && *plugin.config.Flags.MOFEDEnabled {
		response.Envs["NVIDIA_MOFED"] = "enabled"
	}

	// The following modifications are only made if at least one non-CDI device
	// list strategy is selected.
	if plugin.deviceListStrategies.AllCDIEnabled() {
		return response, nil
	}

	if plugin.deviceListStrategies.Includes(spec.DeviceListStrategyEnvVar) {
		plugin.updateResponseForDeviceListEnvVar(response, deviceIDs...)
		plugin.updateResponseForImexChannelsEnvVar(response)
	}
	if plugin.deviceListStrategies.Includes(spec.DeviceListStrategyVolumeMounts) {
		plugin.updateResponseForDeviceMounts(response, deviceIDs...)
	}
	if plugin.config.Flags.Plugin.PassDeviceSpecs != nil && *plugin.config.Flags.Plugin.PassDeviceSpecs {
		response.Devices = append(response.Devices, plugin.apiDeviceSpecs(*plugin.config.Flags.NvidiaDevRoot, requestIds)...)
	}
	return response, nil
}

// updateResponseForMPS ensures that the ContainerAllocate response contains the information required to use MPS.
// This includes per-resource pipe and log directories as well as a global daemon-specific shm
// and assumes that an MPS control daemon has already been started.
func (plugin nvidiaDevicePlugin) updateResponseForMPS(response *pluginapi.ContainerAllocateResponse) {
	plugin.mps.updateReponse(response)
}

// updateResponseForCDI updates the specified response for the given device IDs.
// This response contains the annotations required to trigger CDI injection in the container engine or nvidia-container-runtime.
func (plugin *nvidiaDevicePlugin) updateResponseForCDI(response *pluginapi.ContainerAllocateResponse, responseID string, deviceIDs ...string) error {
	var devices []string
	for _, id := range deviceIDs {
		devices = append(devices, plugin.cdiHandler.QualifiedName("gpu", id))
	}
	for _, channel := range plugin.imexChannels {
		devices = append(devices, plugin.cdiHandler.QualifiedName("imex-channel", channel.ID))
	}

	devices = append(devices, plugin.cdiHandler.AdditionalDevices()...)

	if len(devices) == 0 {
		return nil
	}

	if plugin.deviceListStrategies.Includes(spec.DeviceListStrategyCDIAnnotations) {
		annotations, err := plugin.getCDIDeviceAnnotations(responseID, devices...)
		if err != nil {
			return err
		}
		response.Annotations = annotations
	}
	if plugin.deviceListStrategies.Includes(spec.DeviceListStrategyCDICRI) {
		for _, device := range devices {
			cdiDevice := pluginapi.CDIDevice{
				Name: device,
			}
			response.CdiDevices = append(response.CdiDevices, &cdiDevice)
		}
	}

	return nil
}

func (plugin *nvidiaDevicePlugin) getCDIDeviceAnnotations(id string, devices ...string) (map[string]string, error) {
	annotations, err := cdiapi.UpdateAnnotations(map[string]string{}, "nvidia-device-plugin", id, devices)
	if err != nil {
		return nil, fmt.Errorf("failed to add CDI annotations: %v", err)
	}

	if plugin.cdiAnnotationPrefix == spec.DefaultCDIAnnotationPrefix {
		return annotations, nil
	}

	// update annotations if a custom CDI prefix is configured
	updatedAnnotations := make(map[string]string)
	for k, v := range annotations {
		newKey := plugin.cdiAnnotationPrefix + strings.TrimPrefix(k, spec.DefaultCDIAnnotationPrefix)
		updatedAnnotations[newKey] = v
	}

	return updatedAnnotations, nil
}

// PreStartContainer is unimplemented for this plugin
func (plugin *nvidiaDevicePlugin) PreStartContainer(context.Context, *pluginapi.PreStartContainerRequest) (*pluginapi.PreStartContainerResponse, error) {
	return &pluginapi.PreStartContainerResponse{}, nil
}

// dial establishes the gRPC communication with the registered device plugin.
func (plugin *nvidiaDevicePlugin) dial(unixSocketPath string, timeout time.Duration) (*grpc.ClientConn, error) {
	ctx, cancel := context.WithTimeout(plugin.ctx, timeout)
	defer cancel()
	//nolint:staticcheck  // TODO: Switch to grpc.NewClient
	c, err := grpc.DialContext(ctx, unixSocketPath,
		grpc.WithTransportCredentials(insecure.NewCredentials()),
		//nolint:staticcheck  // TODO: WithBlock is deprecated.
		grpc.WithBlock(),
		grpc.WithContextDialer(func(ctx context.Context, addr string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "unix", addr)
		}),
	)
	if err != nil {
		return nil, err
	}

	return c, nil
}

func (plugin *nvidiaDevicePlugin) uniqueDeviceIDsFromAnnotatedDeviceIDs(ids []string) []string {
	var deviceIDs []string
	if *plugin.config.Flags.Plugin.DeviceIDStrategy == spec.DeviceIDStrategyUUID {
		deviceIDs = rm.AnnotatedIDs(ids).GetIDs()
	}
	if *plugin.config.Flags.Plugin.DeviceIDStrategy == spec.DeviceIDStrategyIndex {
		deviceIDs = plugin.rm.Devices().Subset(ids).GetIndices()
	}
	var uniqueIDs []string
	seen := make(map[string]bool)
	for _, id := range deviceIDs {
		if seen[id] {
			continue
		}
		seen[id] = true
		uniqueIDs = append(uniqueIDs, id)
	}
	return uniqueIDs
}

func (plugin *nvidiaDevicePlugin) apiDevices() []*pluginapi.Device {
	return plugin.rm.Devices().GetPluginDevices()
}

// updateResponseForDeviceListEnvVar sets the environment variable for the requested devices.
func (plugin *nvidiaDevicePlugin) updateResponseForDeviceListEnvVar(response *pluginapi.ContainerAllocateResponse, deviceIDs ...string) {
	response.Envs[deviceListEnvVar] = strings.Join(deviceIDs, ",")
}

// updateResponseForImexChannelsEnvVar sets the environment variable for the requested IMEX channels.
func (plugin *nvidiaDevicePlugin) updateResponseForImexChannelsEnvVar(response *pluginapi.ContainerAllocateResponse) {
	var channelIDs []string
	for _, channel := range plugin.imexChannels {
		channelIDs = append(channelIDs, channel.ID)
	}
	if len(channelIDs) > 0 {
		response.Envs[spec.ImexChannelEnvVar] = strings.Join(channelIDs, ",")
	}
}

// updateResponseForDeviceMounts sets the mounts required to request devices if volume mounts are used.
func (plugin *nvidiaDevicePlugin) updateResponseForDeviceMounts(response *pluginapi.ContainerAllocateResponse, deviceIDs ...string) {
	plugin.updateResponseForDeviceListEnvVar(response, deviceListAsVolumeMountsContainerPathRoot)

	for _, id := range deviceIDs {
		mount := &pluginapi.Mount{
			HostPath:      deviceListAsVolumeMountsHostPath,
			ContainerPath: filepath.Join(deviceListAsVolumeMountsContainerPathRoot, id),
		}
		response.Mounts = append(response.Mounts, mount)
	}
	for _, channel := range plugin.imexChannels {
		mount := &pluginapi.Mount{
			HostPath:      deviceListAsVolumeMountsHostPath,
			ContainerPath: filepath.Join(deviceListAsVolumeMountsContainerPathRoot, "imex", channel.ID),
		}
		response.Mounts = append(response.Mounts, mount)
	}
}

func (plugin *nvidiaDevicePlugin) apiDeviceSpecs(devRoot string, ids []string) []*pluginapi.DeviceSpec {
	optional := map[string]bool{
		"/dev/nvidiactl":        true,
		"/dev/nvidia-uvm":       true,
		"/dev/nvidia-uvm-tools": true,
		"/dev/nvidia-modeset":   true,
	}

	paths := plugin.rm.GetDevicePaths(ids)

	var specs []*pluginapi.DeviceSpec
	for _, p := range paths {
		if optional[p] {
			if _, err := os.Stat(p); err != nil {
				continue
			}
		}
		spec := &pluginapi.DeviceSpec{
			ContainerPath: p,
			HostPath:      filepath.Join(devRoot, p),
			Permissions:   "rw",
		}
		specs = append(specs, spec)
	}

	for _, channel := range plugin.imexChannels {
		spec := &pluginapi.DeviceSpec{
			ContainerPath: channel.Path,
			// TODO: The HostPath property for a channel is not the correct value to use here.
			// The `devRoot` there represents the devRoot in the current container when discovering devices
			// and is set to "{{ .*config.Flags.Plugin.ContainerDriverRoot }}/dev".
			// The devRoot in this context is the {{ .config.Flags.NvidiaDevRoot }} and defines the
			// root for device nodes on the host. This is usually / or /run/nvidia/driver when the
			// driver container is used.
			HostPath:    filepath.Join(devRoot, channel.Path),
			Permissions: "rw",
		}
		specs = append(specs, spec)
	}

	return specs
}
