package notify

import (
	"context"
	"encoding/binary"
	"fmt"
	"log/slog"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// Audio format of the synthesised chime (section 6).
const (
	sampleRate = 44100
	bitDepth   = 16
	channels   = 1

	// playTimeout bounds the player process: a stuck pw-play must never hold
	// the daemon's notification path.
	playTimeout = 10 * time.Second
)

// players is the preference order for the default chime.
var players = []string{"pw-play", "paplay", "aplay", "canberra-gtk-play", "ffplay"}

// Sound plays the notification chime. The daemon owns one Sound and calls
// Play once per batch of notifications, never once per card.
type Sound struct {
	Enabled    bool
	Volume     int    // 0-100, maps to the chime's amplitude
	File       string // .wav/.ogg/.mp3 override; empty means the synthesised chime
	Command    string // player override; empty means the players list
	RespectDND bool

	// LookPath, Runner and DND are injectable so tests never play anything.
	LookPath func(string) (string, error)
	Runner   func(ctx context.Context, name string, args ...string) error
	DND      DND

	// TempDir is where a synthesised chime is written; empty means the
	// system temp dir.
	TempDir string
	Log     *slog.Logger
}

func (s *Sound) log() *slog.Logger {
	if s.Log != nil {
		return s.Log
	}
	return slog.Default()
}

// Play plays one chime and returns when playback has finished (or failed).
// It is a no-op when sound is disabled or Do Not Disturb is on.
func (s *Sound) Play(ctx context.Context) error {
	if !s.Enabled {
		return nil
	}
	if s.RespectDND && s.DND.On(ctx) {
		s.log().Debug("chime skipped: do not disturb is on")
		return nil
	}

	file, cleanup, err := s.source()
	if err != nil {
		return err
	}
	defer cleanup()

	name, args, err := s.player(file)
	if err != nil {
		return err
	}

	run := s.Runner
	if run == nil {
		run = runPlayer
	}
	pctx, cancel := context.WithTimeout(ctx, playTimeout)
	defer cancel()

	if err := run(pctx, name, args...); err != nil {
		return fmt.Errorf("play chime with %s: %w", name, err)
	}
	return nil
}

// source returns the audio file to play and the function that cleans it up.
// A configured file is used as is; otherwise the chime is synthesised into a
// temporary WAV for this play.
func (s *Sound) source() (string, func(), error) {
	noop := func() {}
	if s.File != "" {
		if _, err := os.Stat(s.File); err != nil {
			return "", noop, fmt.Errorf("sound.file: %w", err)
		}
		return s.File, noop, nil
	}

	data, err := Chime(s.Volume)
	if err != nil {
		return "", noop, err
	}
	dir := s.TempDir
	if dir == "" {
		dir = os.TempDir()
	}
	f, err := os.CreateTemp(dir, "gitts-chime-*.wav")
	if err != nil {
		return "", noop, fmt.Errorf("chime temp: %w", err)
	}
	name := f.Name()
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		_ = os.Remove(name)
		return "", noop, fmt.Errorf("chime write: %w", err)
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(name)
		return "", noop, fmt.Errorf("chime close: %w", err)
	}
	return name, func() { _ = os.Remove(name) }, nil
}

// player resolves the command line that plays file.
func (s *Sound) player(file string) (string, []string, error) {
	if s.Command != "" {
		fields := strings.Fields(s.Command)
		if len(fields) == 0 {
			return "", nil, fmt.Errorf("sound.command is blank")
		}
		look := s.LookPath
		if look == nil {
			look = exec.LookPath
		}
		path, err := look(fields[0])
		if err != nil {
			return "", nil, fmt.Errorf("sound.command %q not found: %w", fields[0], err)
		}
		return path, append(append([]string{}, fields[1:]...), file), nil
	}

	look := s.LookPath
	if look == nil {
		look = exec.LookPath
	}
	for _, candidate := range players {
		path, err := look(candidate)
		if err != nil {
			continue
		}
		switch candidate {
		case "canberra-gtk-play":
			// canberra plays sound IDs/files; -f plays a file.
			return path, []string{"-f", file}, nil
		case "ffplay":
			return path, []string{"-nodisp", "-autoexit", "-loglevel", "error", file}, nil
		default:
			return path, []string{file}, nil
		}
	}
	return "", nil, fmt.Errorf("no audio player found (tried %s; set sound.command)",
		strings.Join(players, ", "))
}

// runPlayer is the real player runner: one process, bounded by the caller's
// context.
func runPlayer(ctx context.Context, name string, args ...string) error {
	cmd := exec.CommandContext(ctx, name, args...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		msg := strings.TrimSpace(string(out))
		if msg != "" {
			return fmt.Errorf("%s: %s", err, msg)
		}
		return err
	}
	return nil
}

// Chime synthesises the default gitts chime as a WAV: three rising notes,
// each a sine plus a little second harmonic under an exponential decay,
// 44.1 kHz, 16-bit, mono (section 6).
//
// volume is 0-100 and scales the peak amplitude. The default of 25 maps to
// 0.1 of full scale on purpose: the previous version was far too loud.
func Chime(volume int) ([]byte, error) {
	notes := []float64{
		440.00, // A4
		554.37, // C#5
		659.25, // E5
	}
	const (
		noteSeconds = 0.30
		decay       = 0.11 // exponential decay time constant, seconds
		peak        = 0.40 // amplitude at volume 100
	)

	amp := peak * float64(clamp(volume, 0, 100)) / 100
	if amp == 0 {
		// Still a valid, silent WAV: volume 0 means silence, not silence
		// plus an error.
		return wav(samplesFor(notes, noteSeconds, decay, 0)), nil
	}
	return wav(samplesFor(notes, noteSeconds, decay, amp)), nil
}

// samplesFor renders the notes into 16-bit PCM samples, with a short fade in
// and out per note so there is no click at the edges.
func samplesFor(notes []float64, noteSeconds, decay, amp float64) []int16 {
	perNote := int(noteSeconds * sampleRate)
	fade := int(math.Round(0.008 * float64(sampleRate))) // 8 ms
	out := make([]int16, 0, perNote*len(notes))

	for _, freq := range notes {
		for i := 0; i < perNote; i++ {
			t := float64(i) / sampleRate
			// Fundamental plus a quieter octave: a bare sine sounds
			// thin, a little second harmonic makes it a chime.
			v := math.Sin(2*math.Pi*freq*t) + 0.25*math.Sin(2*math.Pi*2*freq*t)
			env := math.Exp(-t / decay)
			// Fade in/out to kill the click at the note boundaries.
			gain := 1.0
			if i < fade {
				gain = float64(i) / float64(fade)
			}
			if left := perNote - i; left < fade {
				gain = float64(left) / float64(fade)
			}
			s := amp * env * gain * v
			out = append(out, int16(math.Round(clampF(s, -1, 1)*32767)))
		}
	}
	return out
}

// wav wraps PCM samples in a RIFF/WAVE header.
func wav(samples []int16) []byte {
	dataBytes := len(samples) * 2
	buf := make([]byte, 44+dataBytes)

	copy(buf[0:4], "RIFF")
	binary.LittleEndian.PutUint32(buf[4:8], uint32(36+dataBytes))
	copy(buf[8:12], "WAVE")
	copy(buf[12:16], "fmt ")
	binary.LittleEndian.PutUint32(buf[16:20], 16) // PCM fmt chunk size
	binary.LittleEndian.PutUint16(buf[20:22], 1)  // PCM
	binary.LittleEndian.PutUint16(buf[22:24], channels)
	binary.LittleEndian.PutUint32(buf[24:28], sampleRate)
	binary.LittleEndian.PutUint32(buf[28:32], sampleRate*channels*bitDepth/8)
	binary.LittleEndian.PutUint16(buf[32:34], channels*bitDepth/8)
	binary.LittleEndian.PutUint16(buf[34:36], bitDepth)
	copy(buf[36:40], "data")
	binary.LittleEndian.PutUint32(buf[40:44], uint32(dataBytes))
	for i, s := range samples {
		binary.LittleEndian.PutUint16(buf[44+i*2:], uint16(s))
	}
	return buf
}

func clamp(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func clampF(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

// ChimePath is a helper for tests and for `gitts test`: write the chime to
// path so it can be inspected or played by hand.
func ChimePath(path string, volume int) error {
	data, err := Chime(volume)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("chime dir: %w", err)
	}
	return os.WriteFile(path, data, 0o644)
}
