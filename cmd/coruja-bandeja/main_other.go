//go:build !windows

// Command coruja-bandeja é o ícone do agente na bandeja do Windows (perto do relógio). Só existe no Windows.
package main

import "fmt"

func main() { fmt.Println("o ícone da bandeja só existe no agente para Windows") }
