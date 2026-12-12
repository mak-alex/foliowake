package narrationandroid

import (
	"context"
	"encoding/json"

	"github.com/egoist/mygo"
)

type State struct {
	ID       string `json:"id"`
	Seq      int    `json:"seq"`
	Audible  int    `json:"audible_seq"`
	Revision int    `json:"revision"`
	Wanted   bool   `json:"wanted"`
	Playing  bool   `json:"playing"`
	Loading  bool   `json:"loading"`
	Finished bool   `json:"finished"`
	Error    string `json:"error"`
}

func Call(ctx context.Context, method string, args any, reply any) error {
	return mygo.Native("libreshelfNarration").Call(ctx, method, args, reply)
}

func OnState(fn func(State)) func() {
	return mygo.Native("libreshelfNarration").On("state", func(data []byte) {
		var state State
		if json.Unmarshal(data, &state) == nil {
			fn(state)
		}
	})
}
