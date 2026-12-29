package llama

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestAskFinalContentOnly(t *testing.T) {
	for _, content := range []string{"65", ""} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			fmt.Fprintf(w, `{"choices":[{"message":{"content":%q,"reasoning_content":"65"}}],"timings":{"predicted_per_second":42}}`, content)
		}))
		reply, err := (&Process{URL: server.URL}).Ask(t.Context(), "test", 256, false)
		server.Close()
		if err != nil || reply.Text != content || reply.Speed.Write != 42 {
			t.Fatalf("unexpected reply %+v, error %v", reply, err)
		}
	}
}
