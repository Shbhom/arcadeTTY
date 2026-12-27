package arcade

import (
	"github.com/shubhom/arcadeTTY/internal/sandbox"
	"github.com/shubhom/arcadeTTY/internal/workspace"
)

func buildGameEnvironment(
	term string,
	w *workspace.Workspace,
) []string {
	return sandbox.BuildDevelopmentEnvironment(
		term,
		w.Path(),
	)
}
