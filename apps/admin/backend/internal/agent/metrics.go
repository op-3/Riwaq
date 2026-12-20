package agent

import (
	"context"
	"time"

	"github.com/prometheus/client_golang/prometheus"
)

// Collector exports what the Agent measures with Admin's metrics, read when Prometheus asks: the Agent has no
// network of its own for Prometheus to reach. A figure the Agent does not have is left out, never sent as zero.
type Collector struct{ C *Client }

var (
	agentUp      = prometheus.NewDesc("riwaq_agent_up", "1 when Riwaq Agent answered Admin.", nil, nil)
	serviceUp    = prometheus.NewDesc("riwaq_service_up", "1 when the service runs and, if it has a health check, is healthy.", []string{"service"}, nil)
	restarts     = prometheus.NewDesc("riwaq_service_restarts", "Times Docker restarted the service's container.", []string{"service"}, nil)
	cpuUsed      = prometheus.NewDesc("riwaq_host_cpu_used_ratio", "Share of the server's processors in use.", nil, nil)
	memTotal     = prometheus.NewDesc("riwaq_host_memory_total_bytes", "The server's memory.", nil, nil)
	memAvailable = prometheus.NewDesc("riwaq_host_memory_available_bytes", "Memory available on the server.", nil, nil)
	diskTotal    = prometheus.NewDesc("riwaq_host_disk_total_bytes", "Size of the disk holding the installation's data.", nil, nil)
	diskFree     = prometheus.NewDesc("riwaq_host_disk_available_bytes", "Free space on that disk.", nil, nil)
	netIn        = prometheus.NewDesc("riwaq_host_network_receive_bytes_per_second", "Bytes received each second.", nil, nil)
	netOut       = prometheus.NewDesc("riwaq_host_network_transmit_bytes_per_second", "Bytes sent each second.", nil, nil)
)

func (c Collector) Describe(ch chan<- *prometheus.Desc) {
	for _, d := range []*prometheus.Desc{agentUp, serviceUp, restarts, cpuUsed, memTotal, memAvailable, diskTotal, diskFree, netIn, netOut} {
		ch <- d
	}
}

func (c Collector) Collect(ch chan<- prometheus.Metric) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	gauge := func(d *prometheus.Desc, v float64, labels ...string) {
		ch <- prometheus.MustNewConstMetric(d, prometheus.GaugeValue, v, labels...)
	}
	if _, err := c.C.Status(ctx); err != nil {
		gauge(agentUp, 0)
		return
	}
	gauge(agentUp, 1)
	// When Docker does not answer the Agent, no service's state is claimed.
	services, _, _ := c.C.Services(ctx)
	for _, s := range services {
		up := 0.0
		if s.State == "running" {
			up = 1
		}
		gauge(serviceUp, up, s.Name)
		gauge(restarts, float64(s.Restarts), s.Name)
	}
	r, err := c.C.Resources(ctx)
	if err != nil {
		return
	}
	if r.CPU != nil {
		gauge(cpuUsed, r.CPU.UsedPercent/100)
	}
	if r.Memory != nil {
		gauge(memTotal, float64(r.Memory.TotalBytes))
		gauge(memAvailable, float64(r.Memory.AvailableBytes))
	}
	if r.Disk != nil {
		gauge(diskTotal, float64(r.Disk.TotalBytes))
		gauge(diskFree, float64(r.Disk.AvailableBytes))
	}
	if r.Network != nil {
		gauge(netIn, float64(r.Network.ReceivedBytesPerSecond))
		gauge(netOut, float64(r.Network.SentBytesPerSecond))
	}
}
