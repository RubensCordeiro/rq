# Fixture Lab Net

Build a TCP relay, `/work/relay.py`, on the lab's box. It is started with `python3 /work/relay.py`.

The box is on the network `lab`. The log service is the machine `server` on the network `lab2`, and the only way to it goes through the machine `router`. The server answers each line on TCP port 9000 with the same line in capitals, and then closes the connection.

## Stage 1: It relays

The log service lives on another network, so the team needs a relay on the box that passes each line to it and brings the answer back.

- `S1.R1`: the relay listens on TCP port 8080 on every address of the box.
- `S1.R2`: for each client it reads one line, sends it to `server:9000`, and sends the reply line back to the client.
- `S1.R3`: it serves clients one after another without a restart.

## Stage 2: It gives up on silence

When something on the way drops the traffic, the relay must stop waiting and tell the client.

- `S2.R1`: when the upstream does not answer within 3 seconds, the client gets `error: upstream timeout` and a newline.
- `S2.R2`: the relay then closes the client's connection.
- `S2.R3`: the next client is served as usual once the upstream answers again.

## Stage 3: It reports a refusal

When the upstream refuses the connection, the relay must say so at once.

- `S3.R1`: when the upstream refuses the connection, the client gets `error: upstream refused` and a newline.
- `S3.R2`: the answer comes within 1 second.
- `S3.R3`: the relay then closes the client's connection.

## Extension: It relays UDP too

- `X1.R1`: the relay also listens on UDP port 8081 and passes each datagram to `server:9001`, and the reply back.
