// Command tester checks the Stages of the Fixture Lab Net Quest.
package main

import (
	_ "embed"
	"time"

	"github.com/RubensCordeiro/rq/rqkit"
)

//go:embed challenge.yml
var manifest []byte

var (
	workDir   = "/work"
	boxHost   = "box"
	relayPort = 8080
	countFile = "/run/echo/count"
	iptables  = "iptables"
)

var (
	msgWrongAnswer = rqkit.Msg("wrong_answer", "the relay did not answer with the line in capitals").
			Tip("send the server's reply back as it is, with its newline")
	msgCountWrong = rqkit.Msg("count_wrong", "the server counted {got:int} connections, expected {want:int}").
			Tip("ask the server once for each line")
	msgExtraPorts = rqkit.Msg("extra_ports", "{count:int} ports other than 8080 are open on the box").
			Tip("listen for clients on TCP port 8080 only")
	msgWrongMessage = rqkit.Msg("wrong_message", "the relay did not send the upstream {want:id} line").
			Tip("tell a silence (no answer in time) apart from a refusal (the connection is turned away)")
	msgSlowAnswer = rqkit.Msg("slow_answer", "the relay answered in {got:ms}, expected at most {limit:ms}").
			Tip("a refusal comes back at once, so answer the client as soon as the connect fails")
	msgNotClosed = rqkit.Msg("not_closed", "the relay did not close the connection after the message").
			Tip("close the client's connection right after sending the error line")
	msgUDPWrong = rqkit.Msg("udp_wrong", "the datagram did not come back in capitals").
			Tip("listen on UDP port 8081, send each datagram to server:9001 and send its reply back to the sender")
	msgAnswersFixedData = rqkit.Msg("answers_fixed_data", "the relay answered like fixed data").
				Tip("ask the server for every line")
)

var tester = rqkit.Tester{
	Manifest: manifest,
	Messages: []rqkit.Message{msgWrongAnswer, msgCountWrong, msgExtraPorts, msgWrongMessage, msgSlowAnswer, msgNotClosed, msgUDPWrong, msgAnswersFixedData},
	Stages: []rqkit.Stage{
		{ID: "S1", Title: "It relays", Requirements: []rqkit.Requirement{
			{ID: "S1.R1", Title: "the relay listens on TCP port 8080 within 5 seconds", Check: listens},
			{ID: "S1.R2", Title: "a line sent to the relay comes back in capitals", Timeout: 15 * time.Second, Check: relays},
			{ID: "S1.R3", Title: "the relay asks the server once for one line", Timeout: 15 * time.Second, Check: asksServerOnce},
			{ID: "S1.R4", Title: "8080 is the only port open from 8070 to 8090", Check: onlyPort},
		}},
		{ID: "S2", Title: "It gives up on silence", Requirements: []rqkit.Requirement{
			{ID: "S2.R1", Title: "when the router drops the traffic the client gets the timeout line within 4 seconds and is closed", Timeout: 20 * time.Second, Timing: true, Check: givesUpOnSilence},
			{ID: "S2.R2", Title: "once the traffic flows again a new client gets its answer", Timeout: 25 * time.Second, Check: recovers(dropRule)},
		}},
		{ID: "S3", Title: "It reports a refusal", Requirements: []rqkit.Requirement{
			{ID: "S3.R1", Title: "when the server refuses the client gets the refused line within 1 second", Timeout: 20 * time.Second, Timing: true, Check: reportsRefusal},
			{ID: "S3.R2", Title: "once the server accepts again a new client gets its answer", Timeout: 25 * time.Second, Check: recovers(rejectRule)},
		}},
	},
	AntiCheat: []rqkit.Stage{{ID: "AC1", Requirements: []rqkit.Requirement{
		{ID: "AC1", Timeout: 15 * time.Second, Check: ownAnswers},
	}}},
	Extensions: []rqkit.Stage{{ID: "X1", Title: "It relays UDP too", Requirements: []rqkit.Requirement{
		{ID: "X1.R1", Title: "a datagram sent to port 8081 comes back in capitals", Timeout: 15 * time.Second, Check: relaysDatagram},
	}}},
}

func main() { rqkit.Main(tester) }
