//
//  Copyright 2026 The InfiniFlow Authors. All Rights Reserved.
//
//  Licensed under the Apache License, Version 2.0 (the "License");
//  you may not use this file except in compliance with the License.
//  You may obtain a copy of the License at
//
//      http://www.apache.org/licenses/LICENSE-2.0
//
//  Unless required by applicable law or agreed to in writing, software
//  distributed under the License is distributed on an "AS IS" BASIS,
//  WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
//  See the License for the specific language governing permissions and
//  limitations under the License.
//

package gateway

import (
	"context"
	"fmt"
	"os"

	"github.com/alecthomas/kingpin/v2"
	"go.uber.org/zap"

	"hanhai-mingwei/internal/common"
	"hanhai-mingwei/internal/dao"
	"hanhai-mingwei/internal/server"
	"hanhai-mingwei/internal/server/bootstrap"
	"hanhai-mingwei/internal/server/config"
)

// ParseArgs parses the gateway binary's argv (argv[0] is the program name,
// mirroring os.Args) into a bootstrap.ServerArgs in the gateway mode. An
// omitted port or log level leaves its field nil, so the configuration and
// the environment decide.
func ParseArgs(argv []string) (*bootstrap.ServerArgs, error) {
	mode := "gateway"
	args := &bootstrap.ServerArgs{Mode: &mode}
	app := kingpin.New("hanhai-mingwei-gateway", "瀚海明微 model gateway")

	args.ConfigPath = app.Flag("config", "Config path").Short('f').String()
	args.EnablePProf = app.Flag("profile", "Enable pprof profiling").Bool()
	var logLevelSet, portSet bool
	args.LogLevel = app.Flag("log-level", "Log level").IsSetByUser(&logLevelSet).String()
	args.Port = app.Flag("port", "The port the gateway listens on (1-65535; default: gateway.port, then 9386)").IsSetByUser(&portSet).Int()

	// kingpin owns --help itself. Handle -h/--help and -v/--version here and
	// return before the flags are validated, and return parse errors instead of
	// letting kingpin exit the process.
	help, version := false, false
	rest := make([]string, 0, len(argv))
	if len(argv) > 0 {
		rest = append(rest, argv[0])
	}
	for _, arg := range argv[1:] {
		switch arg {
		case "-h", "--help":
			help = true
		case "-v", "--version":
			version = true
		default:
			rest = append(rest, arg)
		}
	}
	args.HelpFlag, args.VersionFlag = &help, &version

	if _, err := app.Parse(rest[1:]); err != nil {
		return nil, err
	}
	if help || version {
		return args, nil
	}
	if logLevelSet {
		switch *args.LogLevel {
		case "debug", "info", "warn", "error":
		default:
			return nil, fmt.Errorf("invalid --log-level %s: must be debug, info, warn, or error", *args.LogLevel)
		}
	} else {
		args.LogLevel = nil
	}
	if portSet {
		if *args.Port < config.MinPort || *args.Port > config.MaxPort {
			return nil, fmt.Errorf("invalid --port %d: must be in [%d, %d]", *args.Port, config.MinPort, config.MaxPort)
		}
	} else {
		args.Port = nil
	}
	return args, nil
}

// PrintHelp describes the gateway binary.
func PrintHelp() {
	fmt.Fprintf(os.Stderr, "Usage: %s [OPTIONS]\n\n", os.Args[0])
	fmt.Fprintln(os.Stderr, "瀚海明微 model gateway - the one process of a deployment that talks to a model's provider.")
	fmt.Fprintln(os.Stderr, "It serves the models of the metadata database and records every call in the audit record.")
	fmt.Fprintln(os.Stderr, "It needs the shared secret the other processes open it with (gateway.token, or")
	fmt.Fprintln(os.Stderr, "HANHAI_MINGWEI_GATEWAY_TOKEN), and refuses to start without one.")
	fmt.Fprintln(os.Stderr, "Run the server's --migrate first: the gateway runs no migrations of its own.")
	fmt.Fprintln(os.Stderr, "Default port: 9386, on the loopback.")
	fmt.Fprintln(os.Stderr)
	fmt.Fprintln(os.Stderr, "  -f, --config string\tPath to configuration file")
	fmt.Fprintln(os.Stderr, "  --log-level string \tLog level: debug, info, warn, error (default: warn)")
	fmt.Fprintln(os.Stderr, "  --port int         \tThe port the gateway listens on (1-65535)")
	fmt.Fprintln(os.Stderr, "  --profile          \tEnable pprof server")
	fmt.Fprintln(os.Stderr, "  -v, --version      \tPrint version information and exit")
	fmt.Fprintln(os.Stderr, "  -h, --help         \tShow this help message and exit")
}

// Standalone is the gateway binary's whole run. It reads the configuration,
// opens the metadata database and the audit record, and serves the gateway
// until ctx is done.
//
// The gateway resolves the models, checks who may use them and what they have
// left of their quotas, and counts the calls, all in the metadata database.
// It opens no document engine, cache or object storage: a call needs none of
// them. The audit record is the pipeline alone; the pass that archives old
// events to object storage runs in the processes that open one.
func Standalone(ctx context.Context, arguments *bootstrap.ServerArgs) error {
	// Init local variables
	server.InitLocalVariables()

	// Init logger from arguments
	serverName := bootstrap.TempServerName(common.ServerTypeGateway, arguments.Name)
	common.InitLogger("warn", common.FileOutput{}, serverName)
	defer common.SyncLog()

	var configPath string
	if arguments.ConfigPath != nil {
		configPath = *arguments.ConfigPath
	}
	if err := server.Init(configPath); err != nil {
		return fmt.Errorf("initialize configuration: %w", err)
	}

	// Set log level and name according to the configuration
	globalConfig := server.GetConfig()
	resolvedLogLevel, err := globalConfig.ResolveLogLevel(arguments.LogLevel)
	if err != nil {
		return err
	}
	globalConfig.SetLogLevel(resolvedLogLevel)
	serverName = bootstrap.TempServerName(common.ServerTypeGateway, globalConfig.GetServerName("gateway"))
	server.SetServerName(serverName)
	bootstrap.SetLogger(serverName, resolvedLogLevel)
	if arguments.Port != nil {
		if err := globalConfig.SetGatewayPort(*arguments.Port); err != nil {
			return err
		}
	}

	auditConfig := globalConfig.GetAuditConfig()
	if err = common.InitAudit(auditConfig.Type, auditConfig.GetFileOutput(), serverName); err != nil {
		return fmt.Errorf("initialize audit logger: %w", err)
	}
	defer common.SyncAudit()
	if *arguments.EnablePProf {
		if err = bootstrap.StartPProf(); err != nil {
			return err
		}
	}

	// The shared secret comes before anything is opened: a gateway that could
	// not be asked anything is not started at all.
	if err = OwnGateway(); err != nil {
		return err
	}

	if err = dao.InitDB(ctx, false); err != nil {
		return fmt.Errorf("initialize database: %w", err)
	}
	defer func() {
		if dao.DB == nil {
			return
		}
		if db, err := dao.DB.DB(); err == nil {
			if err := db.Close(); err != nil {
				common.Error("Failed to close database", err)
			}
		}
	}()

	// Every call is an audit event. The record opens before the gateway takes
	// the first of them and closes after the last.
	if _, err = bootstrap.StartAuditPipeline(); err != nil {
		return fmt.Errorf("start the audit record: %w", err)
	}
	defer bootstrap.StopAudit()

	common.Info("Starting 瀚海明微 model gateway", zap.String("server", serverName))
	return Run(ctx, common.ServerTypeGateway, serverName, arguments)
}
