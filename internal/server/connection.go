package server

import (
	"bufio"
	"errors"
	"io"
	"log"
	"net"
	"time"

	"tinycache/internal/protocol"
)

func (s *Server) serveConn(conn net.Conn) {
	defer s.wg.Done()
	defer func() {
		<-s.sem
		s.untrackConn(conn)
		_ = conn.Close()
		if s.metrics != nil {
			s.metrics.DecConnectedClients()
		}
		if r := recover(); r != nil {
			if s.logger != nil {
				s.logger.Printf("recovered panic on client %s: %v", conn.RemoteAddr(), r)
			}
		}
	}()

	parser := protocol.NewParser(conn, s.cfg.MaxRequestSize, s.cfg.MaxArgs)
	writer := bufio.NewWriterSize(conn, 16*1024)

	for {
		if s.cfg.IdleTimeout > 0 {
			_ = conn.SetReadDeadline(time.Now().Add(s.cfg.IdleTimeout))
		}

		args, err := parser.ReadCommand()
		if err != nil {
			if isProtocolRejection(err) {
				s.writeAndFlushError(conn, writer, err.Error())
			}
			return
		}

		res := s.handler.Handle(args)
		if err := protocol.WriteValue(writer, res.Value); err != nil {
			return
		}

		// Flush immediately unless additional pipelined commands are already buffered.
		if parser.Buffered() == 0 || res.CloseAfterWrite {
			if s.cfg.IdleTimeout > 0 {
				_ = conn.SetWriteDeadline(time.Now().Add(s.cfg.IdleTimeout))
			}
			if err := writer.Flush(); err != nil {
				return
			}
		}

		if res.CloseAfterWrite {
			return
		}
	}
}

func (s *Server) writeAndFlushError(conn net.Conn, w *bufio.Writer, msg string) {
	if s.cfg.IdleTimeout > 0 {
		_ = conn.SetWriteDeadline(time.Now().Add(s.cfg.IdleTimeout))
	}
	if err := protocol.WriteError(w, "ERR "+msg); err == nil {
		_ = w.Flush()
	}
}

func isProtocolRejection(err error) bool {
	return errors.Is(err, protocol.ErrProtocol) ||
		errors.Is(err, protocol.ErrRequestTooLarge) ||
		errors.Is(err, protocol.ErrTooManyArgs) ||
		errors.Is(err, protocol.ErrUnsupportedType)
}

func rejectMaxClients(conn net.Conn, logger *log.Logger) {
	defer conn.Close()
	_ = conn.SetWriteDeadline(time.Now().Add(2 * time.Second))
	if err := protocol.WriteError(conn, "ERR max number of clients reached"); err != nil && !errors.Is(err, io.EOF) && logger != nil {
		logger.Printf("failed to send max clients error to %s: %v", conn.RemoteAddr(), err)
	}
}
