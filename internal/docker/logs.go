package docker

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

// Stream says which output a log line came from.
type Stream byte

// The numbers are the ones in Docker's log framing.
const (
	Stdout Stream = 1
	Stderr Stream = 2
)

// LogLine is one line of container output, without its line ending.
type LogLine struct {
	Stream Stream
	Text   string
}

// LogOptions picks what Logs returns.
type LogOptions struct {
	Follow bool      // keep the stream open for new output
	Since  time.Time // only output at or after this time; zero means from the start
	// Timestamps asks Docker to start each line with the time it was
	// written, in RFC 3339 with nanoseconds, and a space.
	Timestamps bool
	// Tail keeps only the last Tail lines; zero means all of them.
	Tail int
}

const (
	// maxFrame is the largest log frame accepted from the daemon.
	maxFrame = 1 << 20
	// maxLine is the longest line returned; a longer one is dropped whole
	// and LongLineOmitted stands in its place.
	maxLine = 64 << 10
)

// LongLineOmitted stands in for a line longer than maxLine. Such a line is
// dropped whole, up to its line ending: its pieces would each be read as a
// line of their own, so a secret across a cut would be in neither piece to
// hide, and a piece could look like a line the game wrote (SPEC 8.6, 14.8).
const LongLineOmitted = "[a line longer than 64 KiB was left out]"

// LogStream reads a container's output as separate lines. It is for
// containers without a terminal, whose output Docker frames by stream.
type LogStream struct {
	body    io.ReadCloser
	r       *bufio.Reader
	partial [3][]byte // text of a line not yet ended, by Stream
	// long marks a stream whose line not yet ended is past maxLine; its
	// partial then holds the placeholder.
	long       [3]bool
	timestamps bool // each line starts with Docker's time
	queue      []LogLine
}

// Logs opens a container's output. With Follow, the stream stays open until
// the container stops or ctx ends; ctx is the only limit. Close it when done.
func (c *Client) Logs(ctx context.Context, id string, opts LogOptions) (*LogStream, error) {
	if err := checkID(id); err != nil {
		return nil, err
	}
	q := url.Values{
		"stdout": {"1"}, "stderr": {"1"},
		"follow": {strconv.FormatBool(opts.Follow)},
		"tail":   {"all"},
	}
	if opts.Timestamps {
		q.Set("timestamps", "1")
	}
	if opts.Tail > 0 {
		q.Set("tail", strconv.Itoa(opts.Tail))
	}
	if !opts.Since.IsZero() {
		q.Set("since", fmt.Sprintf("%d.%09d", opts.Since.Unix(), opts.Since.Nanosecond()))
	}
	resp, err := c.do(ctx, request{method: http.MethodGet, path: "/containers/" + id + "/logs", query: q, long: opts.Follow}) //nolint:bodyclose // the LogStream closes it
	if err != nil {
		return nil, err
	}
	s := newLogStream(resp.Body)
	s.timestamps = opts.Timestamps
	return s, nil
}

func newLogStream(body io.ReadCloser) *LogStream {
	return &LogStream{body: body, r: bufio.NewReader(body)}
}

// Close ends the stream.
func (s *LogStream) Close() error { return s.body.Close() }

// Next returns the next line, and io.EOF once the stream has ended and every
// line, including a last one with no line ending, has been returned.
func (s *LogStream) Next() (LogLine, error) {
	for len(s.queue) == 0 {
		if err := s.readFrame(); err != nil {
			return LogLine{}, err
		}
	}
	line := s.queue[0]
	s.queue = s.queue[1:]
	return line, nil
}

func (s *LogStream) readFrame() error {
	var hdr [8]byte
	_, err := io.ReadFull(s.r, hdr[:])
	if errors.Is(err, io.EOF) {
		for _, st := range []Stream{Stdout, Stderr} {
			if len(s.partial[st]) > 0 {
				s.emit(st)
			}
		}
		if len(s.queue) > 0 {
			return nil
		}
		return io.EOF
	}
	if err != nil {
		return fmt.Errorf("the log stream broke off: %w", err)
	}
	st := Stream(hdr[0])
	size := binary.BigEndian.Uint32(hdr[4:])
	if (st != Stdout && st != Stderr) || hdr[1]|hdr[2]|hdr[3] != 0 || size > maxFrame {
		return errors.New("the log stream is not in Docker's framed format; the container may have a terminal")
	}
	payload := make([]byte, size)
	if _, err := io.ReadFull(s.r, payload); err != nil {
		if errors.Is(err, io.EOF) {
			err = io.ErrUnexpectedEOF
		}
		return fmt.Errorf("the log stream broke off: %w", err)
	}
	if s.timestamps && (len(s.partial[st]) > 0 || s.long[st]) {
		// Docker's json-file driver splits a long line into entries of
		// 16 KiB and gives each its own time. One here continues a line
		// already started, so its time goes: left in, it would split a
		// secret or a command in the joined line (SPEC 8.6, 14.8).
		payload = trimTime(payload)
	}
	for len(payload) > 0 {
		seg, rest, ended := bytes.Cut(payload, []byte("\n"))
		payload = rest
		switch {
		case s.long[st]:
			// The rest of a line already dropped.
		case len(s.partial[st])+len(seg) > maxLine:
			s.partial[st] = s.omitted(append(s.partial[st], seg[:min(len(seg), 64)]...))
			s.long[st] = true
		default:
			s.partial[st] = append(s.partial[st], seg...)
		}
		if ended {
			s.emit(st)
		}
	}
	return nil
}

// trimTime removes Docker's time and the space after it from the start of
// text, and returns text unchanged when it starts with none.
func trimTime(text []byte) []byte {
	first, rest, ok := bytes.Cut(text, []byte(" "))
	if !ok {
		return text
	}
	if _, err := time.Parse(time.RFC3339Nano, string(first)); err != nil {
		return text
	}
	return rest
}

// omitted is the placeholder for a dropped line that starts with head,
// after Docker's time when the stream has one, so a reader still knows when
// the line was written. The buffer of head is reused.
func (s *LogStream) omitted(head []byte) []byte {
	out := head[:0]
	if s.timestamps {
		if first, _, ok := bytes.Cut(head, []byte(" ")); ok {
			if _, err := time.Parse(time.RFC3339Nano, string(first)); err == nil {
				out = head[:len(first)+1]
			}
		}
	}
	return append(out, LongLineOmitted...)
}

func (s *LogStream) emit(st Stream) {
	s.long[st] = false
	text := bytes.TrimSuffix(s.partial[st], []byte("\r"))
	s.queue = append(s.queue, LogLine{Stream: st, Text: string(text)})
	s.partial[st] = s.partial[st][:0]
}
