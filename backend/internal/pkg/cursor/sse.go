package cursor

import "bytes"

// SSEParser incrementally parses an Anthropic text/event-stream body.
//
// The parser owns its buffers, so chunks may split lines anywhere and a stream
// may deliver many events per read. The event and data slices handed to emit
// alias the parser's scratch space and are only valid for the duration of the
// call: copying them into a per-event structure is the caller's job, and not
// doing so is what keeps the hot path allocation-free.
type SSEParser struct {
	line  []byte
	data  []byte
	event []byte
}

// Feed consumes chunk and calls emit for every complete event.
func (p *SSEParser) Feed(chunk []byte, emit func(event, data []byte) error) error {
	for len(chunk) > 0 {
		index := bytes.IndexByte(chunk, '\n')
		if index < 0 {
			p.line = append(p.line, chunk...)
			return nil
		}
		p.line = append(p.line, chunk[:index]...)
		chunk = chunk[index+1:]

		line := p.line
		if n := len(line); n > 0 && line[n-1] == '\r' {
			line = line[:n-1]
		}
		if len(line) == 0 {
			if err := p.dispatch(emit); err != nil {
				return err
			}
			continue
		}
		switch {
		case line[0] == ':':
			// Comment/keep-alive line.
		case bytes.HasPrefix(line, dataField):
			p.appendData(line[len(dataField):])
		case bytes.HasPrefix(line, eventField):
			p.event = append(p.event[:0], trimLeadingSpace(line[len(eventField):])...)
		}
		p.line = p.line[:0]
	}
	return nil
}

// Close dispatches a trailing event that was not terminated by a blank line.
func (p *SSEParser) Close(emit func(event, data []byte) error) error {
	return p.dispatch(emit)
}

var (
	dataField  = []byte("data:")
	eventField = []byte("event:")
)

func trimLeadingSpace(value []byte) []byte {
	if len(value) > 0 && value[0] == ' ' {
		return value[1:]
	}
	return value
}

func (p *SSEParser) appendData(value []byte) {
	value = trimLeadingSpace(value)
	if len(p.data) > 0 {
		p.data = append(p.data, '\n')
	}
	p.data = append(p.data, value...)
}

func (p *SSEParser) dispatch(emit func(event, data []byte) error) error {
	if len(p.data) == 0 {
		p.event = p.event[:0]
		return nil
	}
	err := emit(p.event, p.data)
	p.data = p.data[:0]
	p.event = p.event[:0]
	return err
}
