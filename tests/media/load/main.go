// Command load puts people into meetings on a LiveKit server and says what reached them: each publishes a camera
// (of constant size, so the figures compare) and a microphone and receives everyone else in the same meeting.
// It measures the server Meet runs; it is a test tool, a module of its own, and is not part of any image.
//
//	load -url ws://… -key K -secret S -rooms 5 -people 10 [-senders 10] [-kbps 400] [-seconds 20]
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"github.com/livekit/protocol/livekit"
	"github.com/livekit/protocol/logger"
	lksdk "github.com/livekit/server-sdk-go/v2"
	"github.com/pion/webrtc/v4"
)

type counts struct {
	packets, bytes, lost atomic.Int64
	tracks               atomic.Int64
}

func main() {
	url, key, secret := flag.String("url", "", ""), flag.String("key", "", ""), flag.String("secret", "", "")
	rooms, people, senders := flag.Int("rooms", 1, "meetings"), flag.Int("people", 10, "people in each"), flag.Int("senders", 0, "how many of them send; 0: all")
	kbps, seconds := flag.Int("kbps", 400, "each camera"), flag.Int("seconds", 20, "measured, after everyone is in")
	flag.Parse()
	logger.InitFromConfig(&logger.Config{Level: "error"}, "load")
	if *senders == 0 {
		*senders = *people
	}
	var c counts
	var measuring atomic.Bool
	receive := func(t *webrtc.TrackRemote, _ *lksdk.RemoteTrackPublication, _ *lksdk.RemoteParticipant) {
		c.tracks.Add(1)
		var last uint16
		first := true
		for {
			p, _, err := t.ReadRTP()
			if err != nil {
				return
			}
			if measuring.Load() {
				c.packets.Add(1)
				c.bytes.Add(int64(p.MarshalSize()))
				if gap := int16(p.SequenceNumber - last); !first && gap > 1 {
					c.lost.Add(int64(gap - 1))
				} else if !first && gap <= 0 {
					c.lost.Add(-1) // it came late, or again after it was counted as lost
				}
			}
			if d := int16(p.SequenceNumber - last); first || d > 0 {
				last, first = p.SequenceNumber, false
			}
		}
	}
	var wg sync.WaitGroup
	var failed atomic.Int64
	limit := make(chan struct{}, 12)
	started := time.Now()
	for r := range *rooms {
		for n := range *people {
			wg.Add(1)
			go func() {
				defer wg.Done()
				limit <- struct{}{}
				defer func() { <-limit }()
				room, err := lksdk.ConnectToRoom(*url, lksdk.ConnectInfo{APIKey: *key, APISecret: *secret, RoomName: fmt.Sprintf("load-%d", r), ParticipantIdentity: fmt.Sprintf("p%d", n)},
					&lksdk.RoomCallback{ParticipantCallback: lksdk.ParticipantCallback{OnTrackSubscribed: receive}})
				if err != nil {
					failed.Add(1)
					log.Print(err)
					return
				}
				if n >= *senders {
					return
				}
				for _, k := range []struct {
					mime   string
					rate   uint32
					bits   uint32
					source livekit.TrackSource
				}{{webrtc.MimeTypeVP8, 90000, uint32(*kbps) * 1000, livekit.TrackSource_CAMERA}, {webrtc.MimeTypeOpus, 48000, 32000, livekit.TrackSource_MICROPHONE}} {
					t, err := lksdk.NewLocalTrack(webrtc.RTPCodecCapability{MimeType: k.mime, ClockRate: k.rate})
					if err == nil {
						var p lksdk.SampleProvider
						if p, err = lksdk.SampleProvider(lksdk.NewNullSampleProvider(k.bits)), error(nil); err == nil {
							t.OnBind(func() { _ = t.StartWrite(p, nil) })
							_, err = room.LocalParticipant.PublishTrack(t, &lksdk.TrackPublicationOptions{Name: k.mime, Source: k.source})
						}
					}
					if err != nil {
						failed.Add(1)
						log.Print(err)
					}
				}
			}()
		}
	}
	wg.Wait()
	want := int64(*rooms * *senders * (*people - 1) * 2)
	for t := time.Now(); c.tracks.Load() < want && time.Since(t) < 20*time.Second; {
		time.Sleep(200 * time.Millisecond)
	}
	joined := time.Since(started)
	fmt.Fprintln(os.Stderr, "measuring")
	measuring.Store(true)
	time.Sleep(time.Duration(*seconds) * time.Second)
	measuring.Store(false)
	p, l := c.packets.Load(), max(0, c.lost.Load())
	_ = json.NewEncoder(os.Stdout).Encode(map[string]any{"rooms": *rooms, "people": *rooms * *people, "failed": failed.Load(), "tracks": c.tracks.Load(), "tracksWanted": want,
		"joinS": joined.Seconds(), "receivedMbps": float64(c.bytes.Load()) * 8 / 1e6 / float64(*seconds), "packetsPerS": p / int64(*seconds), "lossPct": 100 * float64(l) / float64(max(1, p+l))})
}
