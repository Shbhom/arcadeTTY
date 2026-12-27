package arcade

import (
	"context"
	"errors"
	"fmt"
	"log"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/ssh"
	"charm.land/wish/v2"
	"github.com/creack/pty"
	"github.com/shubhom/arcadeTTY/internal/admission"
)

type managedTeaHandler func(
	ctx context.Context,
	sess ssh.Session,
) (tea.Model, []tea.ProgramOption)

func sessionAdmissionMiddleware(
	gate *admission.Gate,
	waitTimeout time.Duration,
) wish.Middleware {
	return func(next ssh.Handler) ssh.Handler {
		return func(sess ssh.Session) {
			releaseLifecycle, err := sessionLifecycle.Acquire()
			if err != nil {
				wish.Fatalln(
					sess,
					"ArcadeTTY is shutting down.",
				)
				return
			}

			defer releaseLifecycle()

			sessionPTY, _, accepted := sess.Pty()

			// Non-interactive requests must not
			// consume player admission slots.
			if !accepted ||
				sess.EmulatedPty() ||
				sessionPTY.Slave == nil {
				next(sess)
				return
			}

			ctx := sess.Context()

			waitCtx, cancel := context.WithTimeout(
				ctx,
				waitTimeout,
			)
			defer cancel()

			ticket, err := gate.Request(waitCtx)

			var release func()

			if err == nil {
				defer ticket.Cancel()

				if position, queued := ticket.Position(); queued {
					if _, writeErr := fmt.Fprintf(
						sess,
						"ArcadeTTY is full. Waiting for a slot (position #%d)...\r\n",
						position,
					); writeErr != nil {
						return
					}
				}

				<-ticket.Ready()

				release, err = ticket.Claim()

				cancel()
			}

			if err != nil {
				switch {
				case errors.Is(err, admission.ErrAdmissionClosed):
					wish.Fatalln(
						sess,
						"ArcadeTTY is shutting down.",
					)

				case errors.Is(err, admission.ErrQueueFull):
					wish.Fatalln(
						sess,
						"The waiting queue is full. Try again later.",
					)

				case errors.Is(err, context.DeadlineExceeded):
					wish.Fatalln(
						sess,
						"Waiting time exceeded. Try again later.",
					)

				case errors.Is(err, context.Canceled):
					return

				default:
					wish.Fatalln(
						sess,
						"Could not admit session.",
					)
				}

				return
			}

			defer release()

			if ctx.Err() != nil ||
				sessionLifecycle.IsShuttingDown() {
				return
			}

			next(sess)
		}
	}
}

func managedTeaMiddleware(handler managedTeaHandler) wish.Middleware {
	return func(next ssh.Handler) ssh.Handler {
		return func(sess ssh.Session) {
			sessionPTY, _, accepted := sess.Pty()

			if !accepted || sess.EmulatedPty() || sessionPTY.Slave == nil {
				wish.Fatalln(sess, "Native terminal required.")
				return
			}

			ctx, cancel := context.WithCancel(sess.Context())
			defer cancel()

			stopShutdown := context.AfterFunc(
				sessionLifecycle.Context(),
				cancel,
			)
			defer stopShutdown()

			if sessionLifecycle.IsShuttingDown() || ctx.Err() != nil {
				return
			}

			model, opts := handler(ctx, sess)
			if model == nil {
				next(sess)
				return
			}

			if ctx.Err() != nil {
				return
			}

			opts = append(opts, tea.WithContext(ctx))

			program := tea.NewProgram(model, opts...)

			resizeDone := make(chan struct{})

			go func() {
				defer close(resizeDone)

				ticker := time.NewTicker(100 * time.Millisecond)
				defer ticker.Stop()

				var lastWidth, lastHeight int

				for {
					select {
					case <-ctx.Done():
						return

					case <-ticker.C:
						rows, cols, err := pty.Getsize(sessionPTY.Slave)
						if err != nil {
							continue
						}

						if rows <= 0 || cols <= 0 {
							continue
						}

						if cols == lastWidth && rows == lastHeight {
							continue
						}

						program.Send(tea.WindowSizeMsg{
							Width:  cols,
							Height: rows,
						})

						lastWidth = cols
						lastHeight = rows
					}
				}
			}()

			_, runErr := program.Run()

			cancel()
			program.Kill()

			<-resizeDone

			if runErr != nil {
				log.Printf("[session] program exited: %v", runErr)
			}

			next(sess)
		}
	}
}
