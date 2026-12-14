package opnborg

import (
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/cnaude/go-syslog/syslog/v3"
	"github.com/natefinch/lumberjack"
	"github.com/sirupsen/logrus"
)

// startRSysLog spin up the internal rsyslog server
func startRSysLog(config *OPNCall) {

	// create store structure
	logStore := filepath.Join(config.Path, "Logs")
	if err := os.MkdirAll(logStore, 0770); err != nil {
		displayChan <- []byte("[RSYSLOG][ERROR][FAIL:UNABLE-TO-CREATE-FILE-STORAGE] " + logStore + ":" + err.Error())
		return
	}

	// setup log storage
	logFile := filepath.Join(logStore, "current.log")
	log := logrus.New()
	log.SetFormatter(&logrus.TextFormatter{})
	log.SetReportCaller(false)
	log.SetOutput(&lumberjack.Logger{
		Filename:   logFile,
		MaxSize:    256,  // max log file size in MB
		MaxBackups: 256,  // max number of old log files to keep (results in max 64GB uncompressed log storage)
		MaxAge:     180,  // max age in days to keep a log file
		Compress:   true, // Compress old log files
	})

	// Wait until the configured DNS-name fetch targets resolve before the
	// first bind (see netgate.go), then bind soft-failing: a failed UDP bind
	// (listen ip not declared on any interface yet) is logged and retried
	// every netProbeEvery seconds instead of dropping the collector for
	// good, so the daemon auto-recovers its syslog listener.
	awaitNetGate(config, "RSYSLOG", 0)

	// setup log server
	for attempt := 1; ; attempt++ {
		channel := make(syslog.LogPartsChannel)
		handler := syslog.NewChannelHandler(channel)
		server := syslog.NewServer()
		server.SetFormat(syslog.RFC5424)
		server.SetHandler(handler)
		if err := server.ListenUDP(config.RSysLog.Server); err != nil {
			displayChan <- []byte("[RSYSLOG][BIND][FAIL] listen interface (udp): " + err.Error() +
				" [ATTEMPT] " + strconv.Itoa(attempt) + ", retrying in " + netProbeEvery.String())
			time.Sleep(netProbeEvery)
			continue
		}
		if err := server.Boot(); err != nil {
			// release the already-bound UDP socket so the retry can rebind
			// the same port
			_ = server.Kill()
			displayChan <- []byte("[RSYSLOG][BIND][FAIL] server " + err.Error() +
				" [ATTEMPT] " + strconv.Itoa(attempt) + ", retrying in " + netProbeEvery.String())
			time.Sleep(netProbeEvery)
			continue
		}

		go func(channel syslog.LogPartsChannel) {
			for line := range channel {
				log.Info(line)
			}
		}(channel)

		// info
		if config.Debug {
			displayChan <- []byte("[RSYSLOG][SPIN-UP-LOG-SERVER] listen interface (udp): " + config.RSysLog.Server)
			displayChan <- []byte("[RSYSLOG][SPIN-UP-LOG-SERVER] logging to: " + logFile)
		}

		server.Wait()
		return
	}
}
