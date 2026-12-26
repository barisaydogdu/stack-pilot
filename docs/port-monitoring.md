# Port monitoring

StackPilot reads which TCP ports are open and which UDP ports are bound on this computer. It compares them with the endpoints of your services. It never connects to a port, never stops its owner and never changes a port by itself.

## Service overview

The **Port** column lists distinct ports detected for the service, including ports opened by child processes and host ports published by Docker. If none are detected, the table shows configured endpoint ports or the custom port in the Browser URL. Remote services use their remote endpoints only. A dash means no port is known.

Hover over a number to check its source. A configured port alone does not confirm that the service is listening. Search by port number or click the column heading to sort.

## Source

Listeners come from `/proc/net/tcp`, `tcp6`, `udp` and `udp6`. Owners come from the socket links in `/proc/PID/fd`. UDP has no listening state, so StackPilot reports **Bound**. Published container ports come from the Docker connection and can exist without a host socket.

## Ownership

| Source | Meaning |
| --- | --- |
| Managed | The process belongs to a service that StackPilot started |
| Docker | A registered container publishes the port |
| StackPilot | The backend itself |
| Unmanaged | Any other process |

Linux hides the open files of other users. Such a port shows **Permission required**. StackPilot does not ask for more permissions and does not guess. A listener that matches an External service only by address is marked as not verified.

## Endpoint status

| Status | Meaning |
| --- | --- |
| Listening, Bound, Published | The expected owner uses the address |
| Different binding | The application listens on another address |
| Missing listener | The service runs, but nothing uses the port |
| Available | The service is stopped and the port was free at the last check |
| Possible conflict | Something else uses or claims the port |
| Bind failure | The last start failed because the port was in use |
| Unknown | The state cannot be determined |

## Conflicts

A conflict has the same transport, port and an overlapping address. A wildcard address overlaps every address of its family. An IPv6 wildcard may include IPv4, depending on a socket option that the kernel tables do not show. Such a case is reported as possible, not certain. Two services of one workspace with the same port are a configuration conflict. Remote services never conflict, because their ports are on another computer.

The startup preview shows conflicts next to the affected service. A service that the same plan stops first does not count. A conflict is a warning and does not block the start.

## Suggest an available port

StackPilot looks at up to 200 higher ports and offers three that no socket and no service uses. Each candidate is bound for a moment and released. The review shows

- variables that follow the endpoint,
- variables that repeat the old number and are not changed,
- other services that receive a new address,
- services that must restart, and
- whether the application needs a manual change.

**Use Port** checks the port again and saves the endpoint. Source files are never edited. If a profile sets the port, edit the profile instead. A free port can still be taken before the start.

## API

| Method and path under `/api/v1` | Purpose |
| --- | --- |
| GET `/ports`, POST `/ports/refresh` | All listeners, endpoints and conflicts |
| GET `/workspaces/{id}/ports`, `/workspaces/{id}/ports/conflicts` | One workspace |
| GET `/services/{id}/ports` | One service |
| POST `/services/{id}/ports/suggest` | `endpoint_id`. Returns alternatives and their impact |
| POST `/services/{id}/ports/apply` | `endpoint_id` and `port`. Returns 409 if the port is in use |

## Limitations

- Sockets inside container namespaces are not listed. Only published ports are.
- Host names other than localhost are not resolved for this comparison.
- A port that opens and closes between two checks is not seen.
