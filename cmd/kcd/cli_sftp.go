package main

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/urfave/cli/v3"
)

// credentialsWaitMessage reports the daemon's configured credentials wait
// instead of hardcoding the 20s default.
func credentialsWaitMessage(cmd *cli.Command) string {
	secs := 20
	if cfg, err := loadConfig(cmd); err == nil && cfg.SFTP.CredentialsTimeoutSecs > 0 {
		secs = cfg.SFTP.CredentialsTimeoutSecs
	}
	return fmt.Sprintf("Requesting SFTP credentials from phone (waiting up to %ds)…", secs)
}

// readOnlyOverride maps --ro/--no-ro onto the client pointer; both absent
// stays nil (daemon default), never a quiet flip back to writable.
func readOnlyOverride(cmd *cli.Command) *bool {
	switch {
	case cmd.Bool("ro"):
		v := true
		return &v
	case cmd.Bool("no-ro"):
		v := false
		return &v
	default:
		return nil
	}
}

// readOnlyFlags is the flag pair shared by every command that can mount.
func readOnlyFlags() []cli.Flag {
	return []cli.Flag{
		&cli.BoolFlag{
			Name:  "ro",
			Usage: "Mount read-only, so the phone's files cannot be deleted through it",
		},
		&cli.BoolFlag{
			Name:  "no-ro",
			Usage: "Mount writable even if `read_only = true` is set in [sftp]",
		},
	}
}

var sftpCmd = &cli.Command{
	Name:  "sftp",
	Usage: "Manage SFTP connections to a device",
	Commands: []*cli.Command{
		{
			Name:      "request",
			Usage:     "Request SFTP connection details from the device",
			ArgsUsage: "<device-id>",
			Description: `Send a kdeconnect.sftp.request to the device, asking it to start its embedded SFTP server.
The device responds with connection credentials on 'kcd watch'.`,
			Action: func(ctx context.Context, cmd *cli.Command) error {
				if cmd.NArg() < 1 {
					return fmt.Errorf("missing device ID")
				}
				cl, err := getClient(cmd)
				if err != nil {
					return err
				}
				if err := cl.SftpMount(cmd.Args().First(), nil); err != nil {
					return err
				}
				fmt.Println("SFTP mount requested. Run 'kcd sftp info' or 'kcd watch' to see details.")
				return nil
			},
		},
		{
			Name:      "info",
			Usage:     "Show cached SFTP connection details for a device",
			ArgsUsage: "<device-id>",
			Description: `Display the cached SFTP server credentials (IP, port, user, volumes).
Use 'kcd sftp request' first to populate the cache.`,
			Flags: []cli.Flag{
				&cli.BoolFlag{
					Name:  "json",
					Usage: "Output raw JSON",
				},
				&cli.BoolFlag{
					Name:  "show-password",
					Usage: "Include the SFTP password (masked by default)",
				},
			},
			Action: func(ctx context.Context, cmd *cli.Command) error {
				if cmd.NArg() < 1 {
					return fmt.Errorf("missing device ID")
				}
				cl, err := getClient(cmd)
				if err != nil {
					return err
				}
				showPassword := cmd.Bool("show-password")
				info, err := cl.SftpInfo(cmd.Args().First(), showPassword)
				if err != nil {
					return err
				}
				if cmd.Bool("json") {
					out, _ := json.Marshal(info)
					fmt.Println(string(out))
					return nil
				}
				password := "*******"
				if showPassword {
					password = info.Password
				}
				fmt.Printf("IP:       %s\n", info.IP)
				fmt.Printf("Port:     %s\n", info.Port)
				fmt.Printf("User:     %s\n", info.User)
				fmt.Printf("Password: %s\n", password)
				fmt.Printf("Path:     %s\n", info.Path)
				if info.Mounted {
					fmt.Printf("Mounted:  yes (%s)\n", info.MountPoint)
				} else {
					fmt.Println("Mounted:  no")
				}
				if len(info.Volumes) > 0 {
					fmt.Println("\nStorage volumes:")
					for _, v := range info.Volumes {
						fmt.Printf("  %s  %s\n", v.Name, v.Path)
					}
				}
				return nil
			},
		},
		{
			Name:      "volumes",
			Usage:     "List available storage volumes on a device",
			ArgsUsage: "<device-id>",
			Description: `Show the browsable storage roots exposed by the device.
Uses the multiPaths/pathNames fields from the cached SFTP credentials.`,
			Flags: []cli.Flag{
				&cli.BoolFlag{
					Name:  "json",
					Usage: "Output raw JSON",
				},
			},
			Action: func(ctx context.Context, cmd *cli.Command) error {
				if cmd.NArg() < 1 {
					return fmt.Errorf("missing device ID")
				}
				cl, err := getClient(cmd)
				if err != nil {
					return err
				}
				volumes, err := cl.SftpVolumes(cmd.Args().First())
				if err != nil {
					return err
				}
				if cmd.Bool("json") {
					out, _ := json.Marshal(volumes)
					fmt.Println(string(out))
					return nil
				}
				if len(volumes) == 0 {
					fmt.Println("No volumes available. Try 'kcd sftp request' first.")
					return nil
				}
				fmt.Printf("%-20s %s\n", "NAME", "PATH")
				for _, v := range volumes {
					fmt.Printf("%-20s %s\n", v.Name, v.Path)
				}
				return nil
			},
		},
		{
			Name:      "mount",
			Usage:     "Request SFTP credentials from the phone, mount storage, and open it in the file manager",
			ArgsUsage: "<device-id>",
			Description: `Send a request, wait for the phone to respond with credentials,
mount the filesystem using the configured backend, and open it in the default
file manager. The default backend is native WebDAV on macOS and sshfs elsewhere.`,
			Flags: readOnlyFlags(),
			Action: func(ctx context.Context, cmd *cli.Command) error {
				if cmd.NArg() < 1 {
					return fmt.Errorf("missing device ID")
				}
				cl, err := getClient(cmd)
				if err != nil {
					return err
				}
				fmt.Println(credentialsWaitMessage(cmd))
				path, err := cl.SftpMountLocal(cmd.Args().First(), readOnlyOverride(cmd))
				if err != nil {
					return err
				}
				fmt.Printf("Mounted at: %s\n", path)
				return nil
			},
		},
		{
			Name:      "unmount",
			Usage:     "Unmount a previously mounted phone filesystem",
			ArgsUsage: "<device-id>",
			Description: `Unmount the mounted phone filesystem for a device.
Safe to call even if already unmounted (returns error in that case).`,
			Action: func(ctx context.Context, cmd *cli.Command) error {
				if cmd.NArg() < 1 {
					return fmt.Errorf("missing device ID")
				}
				cl, err := getClient(cmd)
				if err != nil {
					return err
				}
				if err := cl.SftpUnmount(cmd.Args().First()); err != nil {
					return err
				}
				fmt.Println("Unmounted successfully.")
				return nil
			},
		},
		{
			Name:      "browse",
			Usage:     "Request fresh credentials and browse or mount a storage volume",
			ArgsUsage: "<device-id> [volume-index|volume-name|volume-path]",
			Flags:     readOnlyFlags(),
			Description: `Request fresh SFTP credentials from the phone and either list
available volumes or mount a specific one.

Without a volume argument, lists available volumes with their index, name, and path.

With a volume argument (index, name, or path), mounts that volume using the
configured backend and opens it in the default file manager.

Examples:
  kcd sftp browse myphone
  kcd sftp browse myphone 0
  kcd sftp browse myphone "SD card"
  kcd sftp browse myphone /storage/ABCD-1234`,
			Action: func(ctx context.Context, cmd *cli.Command) error {
				if cmd.NArg() < 1 {
					return fmt.Errorf("missing device ID")
				}
				cl, err := getClient(cmd)
				if err != nil {
					return err
				}

				volume := ""
				if cmd.NArg() > 1 {
					volume = cmd.Args().Get(1)
				}

				fmt.Println(credentialsWaitMessage(cmd))
				path, volumes, err := cl.SftpBrowse(cmd.Args().First(), volume, readOnlyOverride(cmd))
				if err != nil {
					return err
				}

				if path != "" {
					fmt.Printf("Mounted at: %s\n", path)
					return nil
				}

				if len(volumes) == 0 {
					fmt.Println("No storage volumes reported by device.")
					return nil
				}

				fmt.Println("Available volumes:")
				for i, v := range volumes {
					fmt.Printf("  %d. %-30s %s\n", i, v.Name, v.Path)
				}
				fmt.Println("\nMount a volume: kcd sftp browse <device-id> <index|name|path>")
				return nil
			},
		},
	},
}
