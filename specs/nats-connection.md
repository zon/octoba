# NATS Connection Specification

## Purpose

Define how the gateway, controller, and work step start, lose, and recover their NATS connection. See [NATS Connection Design](../docs/design/experience/nats-connection.md).

## Requirements

### Requirement: Startup Wait

`octoba gateway` and `octoba controller` SHALL wait for NATS when it is unreachable at startup. They SHALL retry until the connection opens or the process receives a termination signal. They MUST NOT exit because NATS is unreachable. Each retry SHALL log that the process is waiting for NATS.

A missing or invalid NATS Secret SHALL make the process exit non-zero with the reason. It is not an outage.

`octoba work` SHALL wait for NATS for up to 1 minute. It SHALL then exit with code 1.

#### Scenario: Gateway starts while NATS is down

- GIVEN NATS is unreachable
- WHEN `octoba gateway` starts
- THEN it keeps running
- AND it logs that it is waiting for NATS
- AND it connects once NATS is reachable

#### Scenario: Controller starts while NATS is down

- GIVEN NATS is unreachable
- WHEN `octoba controller` starts
- THEN it keeps running
- AND it connects and reconciles every config once NATS is reachable

#### Scenario: Termination during the wait

- GIVEN a process waiting for NATS at startup
- WHEN it receives a termination signal
- THEN it exits

#### Scenario: Invalid Secret

- GIVEN a NATS Secret with keys for more than one auth method
- WHEN `octoba gateway` starts
- THEN it exits non-zero with the reason
- AND it does not retry

#### Scenario: Work step waits then fails

- GIVEN NATS stays unreachable
- WHEN `octoba work` starts
- THEN it exits with code 1 after 1 minute

### Requirement: Reconnect

After the connection opens, `octoba gateway` and `octoba controller` SHALL reconnect without a limit on attempts or time. They MUST NOT close the connection because NATS stayed down. `octoba work` SHALL reconnect for as long as the step runs.

Each disconnect and each reconnect SHALL log one line that names the process and the reason.

#### Scenario: Long outage

- GIVEN a running gateway or controller
- WHEN NATS is unreachable for longer than 10 minutes
- THEN the process keeps trying
- AND it resumes work when NATS returns

#### Scenario: Outage is logged

- GIVEN a running gateway or controller
- WHEN NATS goes away and returns
- THEN the log holds one disconnect line and one reconnect line

#### Scenario: Controller resyncs after reconnect

- GIVEN a controller that lost its NATS connection
- WHEN the connection returns
- THEN it reconciles every config

### Requirement: Permanent Loss

When the connection closes for a reason that retries cannot fix, `octoba gateway` and `octoba controller` SHALL log the reason and exit non-zero.

#### Scenario: Authentication fails

- GIVEN a running gateway or controller
- WHEN NATS rejects its credential
- THEN the process logs the reason
- AND it exits non-zero

### Requirement: Gateway Readiness

The gateway SHALL serve `GET /readyz` over plain HTTP on port 8081. It SHALL return 200 while its NATS connection is open and 503 otherwise. The chart SHALL use it as the Deployment readiness probe in place of a TCP check on port 8443.

A request that arrives while the gateway cannot publish SHALL get 503. The gateway MUST NOT return 202 for a message it did not store. It SHALL return 202 for a filtered or ignored request as before.

#### Scenario: Gateway is ready

- GIVEN a gateway with an open NATS connection
- WHEN `GET /readyz` arrives on port 8081
- THEN the gateway returns 200

#### Scenario: Gateway has no connection

- GIVEN a gateway whose NATS connection is down
- WHEN `GET /readyz` arrives on port 8081
- THEN the gateway returns 503

#### Scenario: Readiness returns

- GIVEN a gateway that was not ready
- WHEN NATS returns
- THEN `GET /readyz` returns 200

#### Scenario: Publish during an outage

- GIVEN a signed push request and a gateway that cannot publish
- WHEN the request arrives
- THEN the gateway returns 503
- AND the stream holds no message for it

#### Scenario: Filtered request during an outage

- GIVEN a request a filter rejects and a gateway whose NATS connection is down
- WHEN the request arrives
- THEN the gateway returns 202

#### Scenario: Probe replaces the TCP check

- GIVEN a deployed gateway
- WHEN the Deployment is read
- THEN its readiness probe is an HTTP `GET /readyz` on port 8081
- AND it has no TCP probe on port 8443

### Requirement: Work Step Outage

When NATS is unavailable during `octoba work`, the step SHALL fail with a clear error and exit with code 1. An output published before the outage SHALL remain published. A retry MUST NOT publish it twice.

#### Scenario: Outage during output publishing

- GIVEN a command that wrote two outputs and NATS goes away after the first publish
- WHEN `octoba work` cannot publish the second
- THEN it exits with code 1
- AND the error names the NATS failure
- AND a retry publishes only the second output
