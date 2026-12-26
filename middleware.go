package main

import (
	"context"
	"log"

	tea "charm.land/bubbletea/v2"
	"charm.land/ssh"
	"charm.land/wish/v2"
	"charm.land/wish/v2/bubbletea"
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
			_, windowChanges, accepted := sess.Pty()
			if !accepted {
				wish.Fatalln(sess, "No active terminal.")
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

				for {
					select {
					case <-ctx.Done():
						return

					case window, ok := <-windowChanges:
						if !ok {
							return
						}

						program.Send(tea.WindowSizeMsg{
							Width:  window.Width,
							Height: window.Height,
						})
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
