package arcade

import (
	"context"
	"log"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/ssh"
	"charm.land/wish/v2"
	"charm.land/wish/v2/bubbletea"
	"github.com/creack/pty"
)

func sessionAdmissionMiddleware() wish.Middleware {
	return func(next ssh.Handler) ssh.Handler {
		return func(sess ssh.Session) {
			release, err := sessionLifecycle.Acquire()
			if err != nil {
				wish.Fatalln(sess, "ArcadeTTY is shutting down.")
				return
			}

			defer release()

			next(sess)
		}
	}
}

func managedTeaMiddleware(handler bubbletea.Handler) wish.Middleware {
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

			model, opts := handler(sess)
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
