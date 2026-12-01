//go:build js && wasm

package main

import (
	"context"
	"encoding/json"
	"syscall/js"

	"github.com/TTKK-TK/QueueWeave/internal/api"
)

func main() {
	execute := js.FuncOf(func(_ js.Value, args []js.Value) any {
		if len(args) != 2 || args[0].Type() != js.TypeString || args[1].Type() != js.TypeString {
			return `{"ok":false,"error":"expected an operation and JSON string"}`
		}
		result, err := api.Run(context.Background(), args[0].String(), []byte(args[1].String()))
		body := map[string]any{"ok": true, "value": result}
		if err != nil {
			body = map[string]any{"ok": false, "error": err.Error()}
		}
		encoded, err := json.Marshal(body)
		if err != nil {
			return `{"ok":false,"error":"could not encode the simulation result"}`
		}
		return string(encoded)
	})
	js.Global().Set("queueWeaveRun", execute)
	js.Global().Call("queueWeaveReady")
	select {}
}
