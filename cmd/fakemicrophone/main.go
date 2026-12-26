// A microphone server for demos. Every audio or video file in a directory is a microphone,
// and it plays when that microphone is used. Needs ffmpeg.
//
//	go run ./cmd/fakemicrophone ~/demo
package main

import (
	"bufio"
	"bytes"
	"context"
	"flag"
	"fmt"
	"io/fs"
	"log"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	genbackend "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/backend/microphone/v1"
	genmicrophone "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/microphone/v1"
	genutil "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/util"
)

const (
	bytesPerSecond = 16000 * 2
	chunkPeriod    = 40 * time.Millisecond
	chunkBytes     = bytesPerSecond * 40 / 1000
	scanPeriod     = time.Second
)

// Changing it changes the UUID of every file, so rooms wouldn't find theirs anymore
var namespace = uuid.MustParse("b7a3f0de-0d0c-4a43-9d4e-3f6b1d1f2c55")

var extensions = []string{".wav", ".mp3", ".flac", ".ogg", ".opus", ".m4a", ".aac", ".wma", ".mp4", ".mkv", ".mov", ".webm"}

// recording is a file that plays like a microphone. It's a tape: it stops when nobody
// listens, goes on from there the next time, and starts over after the end.
type recording struct {
	name  string
	file  string
	size  int64
	mod   time.Time
	audio []byte // 16000 Hz, mono, 16-bit

	mutex     sync.Mutex
	listeners int
	offset    time.Duration // Where it was at started
	started   time.Time     // Only if there are listeners
}

func (r *recording) id() string { return uuid.NewSHA1(namespace, []byte(r.file)).String() }

func (r *recording) length() time.Duration {
	return time.Duration(len(r.audio)) * time.Second / bytesPerSecond
}

// listen starts the tape if it isn't playing yet, and gets where it is
func (r *recording) listen() time.Duration {
	r.mutex.Lock()
	defer r.mutex.Unlock()
	if r.listeners++; r.listeners == 1 {
		r.started = time.Now()
		log.Printf("▶ %s plays from %s", r.file, clock(r.offset))
	}
	return r.offset + time.Since(r.started)
}

func (r *recording) leave() {
	r.mutex.Lock()
	defer r.mutex.Unlock()
	if r.listeners--; r.listeners > 0 {
		return
	}
	r.offset += time.Since(r.started)
	if r.offset >= r.length() {
		r.offset = 0
		log.Printf("■ %s stopped after the end, and starts over the next time", r.file)
		return
	}
	log.Printf("‖ %s stopped at %s, and goes on from there. Press Enter to start over.", r.file, clock(r.offset))
}

// rewind only changes files that aren't playing
func (r *recording) rewind() {
	r.mutex.Lock()
	defer r.mutex.Unlock()
	if r.listeners == 0 {
		r.offset = 0
	}
}

func clock(at time.Duration) string {
	return fmt.Sprintf("%d:%02d", int(at.Minutes()), int(at.Seconds())%60)
}

// server has the files that can be played right now
type server struct {
	genbackend.UnimplementedMicrophoneBackendServer
	dir string

	mutex      sync.Mutex
	recordings []*recording
	broken     map[string]time.Time // Files that can't be played, so they are only reported once
	changed    chan struct{}        // Closed when the files change
}

func (s *server) get() ([]*recording, <-chan struct{}) {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	return s.recordings, s.changed
}

// scan looks for new, changed, and deleted files
func (s *server) scan() error {
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		return err
	}
	old, _ := s.get()
	var found []*recording
	isChanged := false
	for _, entry := range entries {
		file := entry.Name()
		extension := filepath.Ext(file)
		if strings.HasPrefix(file, ".") || !slices.Contains(extensions, strings.ToLower(extension)) {
			continue
		}
		info, err := os.Stat(filepath.Join(s.dir, file))
		if err != nil || info.IsDir() {
			continue
		}
		// Not while it's still being copied
		if time.Since(info.ModTime()) < 2*scanPeriod && time.Since(info.ModTime()) >= 0 {
			if i := slices.IndexFunc(old, func(r *recording) bool { return r.file == file }); i >= 0 {
				found = append(found, old[i])
			}
			continue
		}
		if i := slices.IndexFunc(old, func(r *recording) bool { return isSame(r, file, info) }); i >= 0 {
			found = append(found, old[i])
			continue
		}
		if s.broken[file].Equal(info.ModTime()) {
			continue
		}
		audio, err := decode(filepath.Join(s.dir, file))
		if err != nil {
			s.broken[file] = info.ModTime()
			log.Printf("Unable to play %s: %v", file, err)
			continue
		}
		added := &recording{name: strings.TrimSuffix(file, extension), file: file, size: info.Size(), mod: info.ModTime(), audio: audio}
		log.Printf("+ %s, %s long", file, clock(added.length()))
		found = append(found, added)
		isChanged = true
	}
	for _, before := range old {
		if !slices.ContainsFunc(found, func(r *recording) bool { return r.file == before.file }) {
			log.Printf("- %s", before.file)
			isChanged = true
		}
	}
	if isChanged {
		s.mutex.Lock()
		s.recordings = found
		close(s.changed)
		s.changed = make(chan struct{})
		s.mutex.Unlock()
	}
	return nil
}

func isSame(r *recording, file string, info fs.FileInfo) bool {
	return r.file == file && r.size == info.Size() && r.mod.Equal(info.ModTime())
}

// decode converts a file to what microphones send
func decode(path string) ([]byte, error) {
	var problem bytes.Buffer
	// file: so a name is never seen as an option or a URL
	command := exec.Command("ffmpeg", "-nostdin", "-v", "error", "-i", "file:"+path, "-vn", "-ac", "1", "-ar", "16000", "-f", "s16le", "-")
	command.Stderr = &problem
	audio, err := command.Output()
	if err != nil {
		if text, _, _ := strings.Cut(strings.TrimSpace(problem.String()), "\n"); text != "" {
			return nil, fmt.Errorf("%s", text)
		}
		return nil, err
	}
	if len(audio) < chunkBytes {
		return nil, fmt.Errorf("there is no sound in it")
	}
	return audio, nil
}

func (s *server) WatchAvailableMicrophones(_ *genbackend.WatchAvailableMicrophonesRequest, stream grpc.ServerStreamingServer[genbackend.WatchAvailableMicrophonesResponse]) error {
	log.Print("The transcription server is connected")
	defer log.Print("The transcription server is gone")
	for {
		recordings, changed := s.get()
		response := &genbackend.WatchAvailableMicrophonesResponse{}
		for _, current := range recordings {
			// Without settings, because it doesn't have any
			response.Microphones = append(response.Microphones, &genmicrophone.Microphone{Uuid: current.id(), Port: "demo-" + current.file, Name: current.name})
		}
		if err := stream.Send(response); err != nil {
			return err
		}
		select {
		case <-stream.Context().Done():
			return stream.Context().Err()
		case <-changed:
		}
	}
}

func (s *server) UpdateMicrophoneSettings(context.Context, *genbackend.UpdateMicrophoneSettingsRequest) (*genbackend.UpdateMicrophoneSettingsResponse, error) {
	return &genbackend.UpdateMicrophoneSettingsResponse{Result: &genbackend.UpdateMicrophoneSettingsResponse_Problems{Problems: &genutil.ProblemList{
		Problems: []*genutil.Problem{{ProblemType: genutil.ProblemType_UNAVAILABLE, Message: "This is a file for a demo, it has no settings"}},
	}}}, nil
}

func (s *server) StreamAudio(req *genbackend.StreamAudioRequest, stream grpc.ServerStreamingServer[genbackend.StreamAudioResponse]) error {
	recordings, _ := s.get()
	i := slices.IndexFunc(recordings, func(r *recording) bool { return r.id() == req.GetMicrophoneUuid() })
	if i < 0 {
		return status.Error(codes.NotFound, "Microphone not found. Check that the file is still there.")
	}
	current := recordings[i]
	position := int(current.listen()/chunkPeriod) * chunkBytes
	defer current.leave()

	// As fast as someone would say it, like a real microphone
	ticker := time.NewTicker(chunkPeriod)
	defer ticker.Stop()
	start, sent := time.Now(), 0
	for {
		select {
		case <-stream.Context().Done():
			return stream.Context().Err()
		case <-ticker.C:
		}
		// More than one if the computer was busy
		for ; sent < int(time.Since(start)/chunkPeriod); sent++ {
			// Silent after the end, a microphone never stops by itself
			samples := make([]byte, chunkBytes)
			if position < len(current.audio) {
				copy(samples, current.audio[position:])
				if position+chunkBytes >= len(current.audio) {
					log.Printf("  %s is at the end, and silent now. The recording can be stopped.", current.file)
				}
			}
			position += chunkBytes
			chunk := &genmicrophone.AudioChunk{Samples: samples, FirstSample: int64(sent) * chunkBytes / 2}
			if err := stream.Send(&genbackend.StreamAudioResponse{Chunk: chunk}); err != nil {
				return err
			}
		}
	}
}

func main() {
	address := flag.String("address", "127.0.0.1:8082", "where to listen")
	flag.Usage = func() {
		fmt.Fprintln(flag.CommandLine.Output(), "Usage: fakemicrophone [-address 127.0.0.1:8082] <directory with audio or video files>")
	}
	flag.Parse()
	log.SetFlags(log.Ltime)
	if flag.NArg() != 1 {
		flag.Usage()
		os.Exit(2)
	}
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		log.Fatal("ffmpeg isn't installed: sudo apt install ffmpeg")
	}

	s := &server{dir: flag.Arg(0), broken: map[string]time.Time{}, changed: make(chan struct{})}
	if err := s.scan(); err != nil {
		log.Fatal(err)
	}
	listener, err := net.Listen("tcp", *address)
	if err != nil {
		log.Fatal(err)
	}
	go func() {
		for range time.Tick(scanPeriod) {
			if err := s.scan(); err != nil {
				log.Print(err)
			}
		}
	}()
	go func() {
		for input := bufio.NewScanner(os.Stdin); input.Scan(); {
			recordings, _ := s.get()
			for _, current := range recordings {
				current.rewind()
			}
			log.Print("Every file that isn't playing starts over the next time")
		}
	}()

	log.Printf("Listening on http://%s. Add that as a microphone server in the app.", *address)
	backend := grpc.NewServer()
	genbackend.RegisterMicrophoneBackendServer(backend, s)
	log.Fatal(backend.Serve(listener))
}
