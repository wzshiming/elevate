# elevate

Run a helper program with administrator privileges behind the system's prompt.

A program that installs a service once, behind that prompt, can then start its helpers through the service without
asking again: the service serves package [broker](https://pkg.go.dev/github.com/wzshiming/elevate/broker), and the
program hands `broker.Client{Path: socket}.Launch` to `elevate.SetBroker`. `elevate.Launch` then tries the service first
and falls back to the prompt when it cannot reach it, or when the service refuses, such as when it runs another build of
the program than the one asking. The service only ever runs its own copy of the program, with arguments that begin with
one of the commands it allows, for the users it lists, whose user ID (or SID on Windows) it checks on each connection.

[![GoDoc](https://pkg.go.dev/badge/github.com/wzshiming/elevate)](https://pkg.go.dev/github.com/wzshiming/elevate)

## License

Licensed under the MIT License. See [LICENSE](https://github.com/wzshiming/elevate/blob/master/LICENSE) for the full license text.
