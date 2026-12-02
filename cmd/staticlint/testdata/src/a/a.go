package main

import "os"

func main() {
	os.Exit(1) // want "вызов os\\.Exit\\(\\) запрещён"
}

func someFunc() {
	os.Exit(2)
}
