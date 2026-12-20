// internal is the service nothing outside the machine is supposed to reach.
package main

import "net/http"

func main() {
	http.ListenAndServe("127.0.0.1:8080", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("Hello from internal service"))
	}))
}
