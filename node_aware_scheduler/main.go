package main

import (
	"fmt"
	"os"

	"k8s.io/component-base/cli"
	"k8s.io/kubernetes/cmd/kube-scheduler/app"

	"cmio-scheduler/pkg/plugins/overcommit"
)

func main() {
	fmt.Println("CMIO Scheduler started with Overcommit plugin!")

	command := app.NewSchedulerCommand(
		app.WithPlugin(overcommit.Name, overcommit.New),
	)

	code := cli.Run(command)
	os.Exit(code)
}
