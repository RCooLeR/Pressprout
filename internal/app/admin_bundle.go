package app

import (
	"github.com/urfave/cli/v3"
	"pressprout/admin"
)

const adminBundleKey = "pressprout.admin-bundle"

func commandAdminBundle(command *cli.Command) *admin.Bundle {
	bundle, _ := command.Root().Metadata[adminBundleKey].(*admin.Bundle)
	return bundle
}
