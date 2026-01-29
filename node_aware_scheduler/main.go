package main

import (
	"fmt"
	"node-aware-scheduler/pkg/plugins/overcommit"
	"os"

	"k8s.io/component-base/cli"
	"k8s.io/kubernetes/cmd/kube-scheduler/app"
)

func main() {
	fmt.Println("Node-Aware Scheduler started with Overcommit plugin!")
	command := app.NewSchedulerCommand(
		app.WithPlugin(overcommit.Name, overcommit.New),
	)

	code := cli.Run(command)
	os.Exit(code)
}
