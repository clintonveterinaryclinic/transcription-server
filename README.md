# Transcription Server
Server for interacting with users and coordinating recordings and transcriptions. Written in Go, using gRPC and MongoDB.

It records what is said in a room as text. The microphones are on [transcription-microphone](https://github.com/clintonveterinaryclinic/transcription-microphone) servers, and [transcription-ai](https://github.com/clintonveterinaryclinic/transcription-ai) turns the speech into text.

- [Getting started](#getting-started)
- [Project layout](#project-layout)
- [Requests](#requests)
- [Users](#users)
- [Rooms](#rooms)
- [Microphone servers](#microphone-servers)
- [Recording](#recording)
- [Sessions](#sessions)
- [Streams](#streams)
- [Errors](#errors)
- [Database](#database)
- [Configuration](#configuration)
- [Deploying](#deploying)
- [Tests](#tests)
- [Adding a request](#adding-a-request)
- [Known limitations](#known-limitations)

## Getting started
```
git clone --recurse-submodules https://github.com/clintonveterinaryclinic/transcription-server.git
```
Open it in its dev container, start the databases with `docker compose up -d --wait` from `local-dev`, then press F5.

Shared protos, env files, Bruno requests and the compose stack are in the `local-dev` submodule. See [its README](local-dev/README.md) for ports, how to regenerate the Go code from the protos, and how to use Bruno.

### Making the first admin
Only admins can add users, so the server makes the first one when it starts. If there are no admins yet, it uses `FIRST_ADMIN_USERNAME` and `FIRST_ADMIN_PASSWORD`. In development that's `admin` and `password`.

Everywhere else, use a strong password and remove both settings once the admin is made. The password of an admin can only be changed in the database.

Servers that start at the same time make the admin together, as long as they have the same settings.

## Project layout
| Path | Purpose |
| --- | --- |
| `main.go` | Connects everything and starts the server |
| `src/config` | Loads the environment variables |
| `src/grpc` | One package per gRPC service, and the interceptors |
| `src/service` | What each request does: validation, permissions, and making the response |
| `src/repository` | Every database query |
| `src/model` | What is stored in the database, and how types like enums are stored |
| `src/microphoneclient` | Stays connected to the microphone servers, and sends them requests |
| `src/recorder` | Records the rooms that should be recording, and saves the text |
| `src/aiclient` | Sends audio to `transcription-ai`, and gets the text |
| `src/mongowrap` | Connects to MongoDB |
| `src/mongotest` | Makes databases for tests |
| `src/microphonetest`, `src/aitest` | A fake microphone server and a fake `transcription-ai` for tests |
| `src/util` | Passwords, random strings, and input validation |
| `src/log` | Logging |
| `src/generated` | Generated from the protos. Not committed, don't edit it. |

A request goes through the interceptors, then `grpc`, `service`, and `repository`.

## Requests
| Service | Request | Who can use it | What it does |
| --- | --- | --- | --- |
| `Version` | `GetVersion` | Everyone | Version of the server |
| `NoAuth` | `Login` | Everyone | Logs in with a username or user code, and returns a session token |
| `Auth` | `WatchSessions` | Logged in | Streams your sessions |
| | `GetThisSession` | Logged in | The session this request was made with |
| | `LogoutHere` | Logged in | Ends this session |
| | `LogoutSomewhere` | Logged in | Ends one of your sessions by its UUID |
| | `LogoutEverywhere` | Logged in | Ends all of your sessions |
| `UserService` | `WatchMyDetails` | Logged in | Streams your details |
| | `UpdateMyDetails` | Logged in | Changes your first name, last name, or alias |
| | `SearchForUser` | `STAFF` and up | Finds active users. Admins find users in every state. |
| `UserAdmin` | `SearchForUser` | `ADMIN` | Finds users in every state |
| | `RegisterUser` | `ADMIN` | Adds a new user, who can log in right away |
| | `UpdateUser` | `ADMIN` | Changes the first name, last name, or alias of a user |
| | `ChangeUserPassword` | `ADMIN` | Changes a password, and logs the user out everywhere |
| | `ResetPasswordAttempts` | `ADMIN` | Unlocks a user who used the wrong password too many times |
| | `UpdateUserState` | `ADMIN` | Activates, disables, or deletes a user, and logs them out everywhere |
| | `UpdateUserPermissions` | `ADMIN` | Changes the privileges of a user |
| `RoomService` | `WatchRooms` | `STAFF` and up | Streams every room, and its last transcription |
| | `AddRoom` | `ADMIN` | Adds a room |
| | `EditRoom` | `ADMIN` | Changes the name or microphone of a room |
| | `DeleteRoom` | `ADMIN` | Deletes a room from the database |
| `TranscriptionService` | `StartRecording` | `STAFF` and up | Starts recording in a room |
| | `PauseRecording` | `STAFF` and up | Stops listening for a while |
| | `ResumeRecording` | `STAFF` and up | Goes on after a pause |
| | `StopRecording` | `STAFF` and up | Ends a recording |
| | `GetTranscriptions` | `STAFF` and up | The transcriptions that were started last, 50 at a time |
| | `WatchTranscription` | `STAFF` and up | Streams the text of a transcription, live |
| `MicrophoneAdmin` | `WatchMicrophoneServers` | `ADMIN` | Streams every microphone server, with its microphones and if it's online |
| | `AddMicrophoneServer` | `ADMIN` | Adds a microphone server |
| | `EditMicrophoneServer` | `ADMIN` | Changes the name or URL of a microphone server |
| | `DeleteMicrophoneServer` | `ADMIN` | Deletes a microphone server, and removes its microphones from their rooms |
| | `UpdateMicrophoneSettings` | `ADMIN` | Changes the gain, high pass, or low pass of a microphone |
| | `StreamAudio` | `ADMIN` | Streams the audio of a microphone, to listen to it |

`WatchSessions`, `WatchMyDetails`, `WatchRooms`, `WatchTranscription`, `WatchMicrophoneServers`, and `StreamAudio` are server streams, everything else is unary. All of them have a request in Bruno.

Update and edit requests only change the fields that are sent. Sending a blank alias, or an empty microphone for a room, removes it.

## Users
**Username:** Unique, and can't be changed. Saved trimmed and in lowercase, so logging in isn't case sensitive.

**User code:** Optional number that can be used to log in instead of the username. Also unique.

**Password:** Only letters, numbers, and special characters, without spaces. Saved as a bcrypt hash.

**Password attempts:** After `MAX_PASSWORD_ATTEMPTS` wrong passwords in a row, nobody can log in as that user until an admin uses `ResetPasswordAttempts` or `ChangeUserPassword`. Devices that are already logged in stay logged in. The right password sets the count back to 0.

**State:** Only `ACTIVE` users can log in, which new users start in. The others are `PENDING_APPROVAL`, `DISABLED`, and `DELETED`. Deleted users stay in the database.

**Privileges:** From lowest to highest: `NONE`, `GUEST`, `STAFF`, `DOCTOR`, `ADMIN`. A user also has everything the lower ones can do. That's checked by comparing their numbers in the proto, so keep them in order.

### Admins are protected
These can only be done in the database itself, even by other admins:
- Changing the password of an admin
- Lowering the privileges of an admin
- Changing the state of an admin to anything other than `ACTIVE` or `DISABLED`

### Searching
A search matches users that have every word somewhere in their username, first name, last name, alias, or user code. The order of the words and the case don't matter. A blank search matches everyone. Results are sorted by state, then first name, then UUID.

A search looks at every user, because a normal index can't find the middle of a word. With 50,000 users that takes about 40 ms, so it doesn't need a search index.

These fields are saved together in `searchable`. If you change one of them in the database, change `searchable` too.

## Rooms
Every room has a unique name, and can have one microphone. Staff, doctors, and admins can see the rooms, but only admins can change them. They are sorted by name, with Exam 2 before Exam 10.

**Microphone:** Can only be in one room, and has to be plugged in when it's chosen. It stays the microphone of that room when it's unplugged later. A room saves the UUID of the microphone and of its server, because two servers can have a microphone with the same UUID.

**Deleting:** Permanent, unlike users. Not possible while the room is being recorded. A transcription copies the name of its room when it starts, so old ones still show where they were made.

## Microphone servers
Computers with microphones, that run [transcription-microphone](https://github.com/clintonveterinaryclinic/transcription-microphone). This server is the client, and uses the requests in `local-dev/proto/cvc/transcription/backend/microphone`. Admins add them, and this server stays connected to each one and saves which microphones they have.

| Field | Purpose |
| --- | --- |
| `_id` | UUID, generated when the server is added |
| `name` | Human readable. Unique. |
| `url` | Where to connect to it, like `http://10.0.0.5:50051` or `https://microphones.example.com`. Unique. `https` uses TLS. Without a port, it's 80 or 443. Always saved in lowercase and without the default port, see `NormalizeURL`. |
| `microphones` | The ones that were available the last time it sent them, each with a `microphone_uuid`, `port`, `name`, and `settings`. Replaced as a whole every time. |
| `online` | If this server is connected to it right now |

Clients never connect to a microphone server themselves. Admins use `MicrophoneAdmin`, and this server passes it on.

**Connecting:** `KeepConnected` in `src/microphoneclient` watches the collection, so it notices by itself when one is added, changed, or deleted. Requests only change the database.
- If it can't connect, or the connection is lost, it tries again every 5 seconds. The microphones and rooms stay the way they are.
- If the other computer loses its power or network, that's noticed after about 30 seconds. Behind Caddy, this only works if Caddy runs on the same computer as the microphone server.
- For `https`, the certificate has to be trusted by the computer this server runs on. For one that you made yourself, set `SSL_CERT_FILE` to a file with your root certificate.

**Deleting:** Permanent. Rooms that use one of its microphones won't have a microphone anymore.

**Settings:** `UpdateMicrophoneSettings` is passed on to the microphone server, which checks and saves them. Its problems are sent to the client the way they are. The new settings come back like any other change to its microphones, so `WatchMicrophoneServers` sends them too. The microphone server has to be online, and has 5 seconds to answer.

Services in `backend` are never registered here. `TestBackendIsSeparate` in `main_test.go` checks that.

The UUID of a microphone is made from the port it's plugged into, so a broken one can be replaced without changing the room.

### Listening
`StreamAudio` lets an admin listen to a microphone. Every listener gets their own connection to the microphone server, which is closed as soon as they stop. The audio isn't changed or saved here.

- **Ending:** It ends with the session and with the admin privileges, like the [other streams](#streams), and also when the microphone server is deleted or gets another URL.
- **Logs:** This can listen in on a room, so the server logs which admin starts and stops listening, and to which microphone and server.
- **Microphone server doesn't answer:** If there is no audio for 5 seconds, the stream ends with `Unavailable`. A microphone also sends audio when it's quiet, so that means something is wrong.
- **Slow clients:** At most 10 pieces of audio wait for a client, which is about 0.4 seconds. After that the oldest is dropped. `first_sample` isn't changed, so the client can see how much is missing. A client that doesn't accept anything for 30 seconds is stopped, because it may be gone while the microphone is still on.
- **What we can't drop:** gRPC keeps about 64 KB for each stream on this server, and as much in the client, together about 4 seconds of audio. A proxy in between can keep a lot more. After a problem with the network, a client can get that old audio all at once, so it has to skip what is too old, or listen again if it stays behind.

## Recording
Everyone from staff up can start, pause, and stop recording in a room, and read what was said. They all see the same: a room can only be recorded once at a time, and anyone can stop what someone else started. **Only the text is saved, never the audio.** What is said is never logged.

Transcriptions have their own collection:
| Field | Purpose |
| --- | --- |
| `_id` | UUID, generated when it's started |
| `room_name` | Human readable name of the room, copied when it's started |
| `room_uuid`, `microphone` | The room, which may be deleted by now, and the microphone it had |
| `started_by` | UUID and full name of the user who started it |
| `started`, `stopped` | Unix timestamps in seconds |
| `state` | `RECORDING`, `PAUSED`, or `STOPPED` |
| `length_ms`, `resumed_ms` | How long it was recording before it was last resumed, and when that was. Pauses don't count. |
| `problem` | Why nothing is transcribed right now, like a microphone that is unplugged |
| `chunks` | The text. Each one has a `time_diff_ms`, which is when it was said since the start, and its `text`. |

**How it works:** Requests only change the database. `Recorder` in `src/recorder` watches the collection, and streams the audio of every room that should be recording from its microphone server to `transcription-ai`. The text that comes back is added to `chunks`. So recording goes on when the app is closed, and after this server restarts.

- **Drafts:** What is being said right now is only kept in memory, and sent to everyone who watches. It becomes a chunk when the sentence is done.
- **Pausing and stopping:** The microphone is closed right away. What was already said is still transcribed, which can take a few seconds. After 30 seconds it gives up on the rest.
- **Problems:** If the microphone or `transcription-ai` doesn't work, it tries again every 3 seconds, and `problem` says why. What is said in the meantime is lost, but the times of the text after it are right.
- **Order:** Chunks are saved in the order they were transcribed. Around a pause that can be different from when they were said, so sort them by `time_diff_ms`.
- **Limit:** At most `MAX_RECORDINGS` rooms at once, also counting the ones that are paused. If two rooms start at exactly the same time, there can be one more.
- **One server:** Only run one of this server on a database. A second one would record everything twice, and drafts are only on the server that made them.

`transcription-ai` has no login and nothing is encrypted by itself, so only this server should be able to connect to it. `AI_URL` can be `https`, the same as the [microphone servers](#microphone-servers).

## Sessions
Logging in returns a session token. Send it in the `x-session-token` metadata of every request, except the ones in `NoAuth` and `GetVersion`.

- Only a SHA-256 hash of the token is saved, so the token can't be read from the database.
- Sessions are saved inside their user. That way, checking the session limit and adding the session is one atomic update.
- A user can have `MAX_SESSIONS` sessions. After that, they have to log out somewhere before they can log in again.
- An expired session can't be used, even if it's still in the database. They are removed when the user logs in, and while they have a `WatchSessions` stream open.
- If the password or state changes while someone is logging in, they don't get a session.

### Interceptors
These run before every request, in this order. If one refuses, the request stops there.
1. **Session:** Finds the user from their token. Handlers can get them with `grpcimpl.GetAuthInfo(ctx)`.
2. **Permissions:** Checks that the user has the privileges for this request. See [below](#permissions).
3. **Stream limit:** Checks that there aren't too many open streams, only for streams.

New requests need a session by default. The exceptions are in `isPublic` in `src/grpc/interceptor.go`.

### Permissions
Requests that need more than being logged in are listed in `requirements` in `src/grpc/permissions.go`:
```go
var requirements = []Requirement{
	RequireAtLeastAdmin(allOf(genuser.UserAdmin_ServiceDesc)),
	RequireAtLeastAdmin(allOf(genmicrophone.MicrophoneAdmin_ServiceDesc)),
	RequireAtLeastAdmin(
		genroom.RoomService_AddRoom_FullMethodName,
		genroom.RoomService_EditRoom_FullMethodName,
		genroom.RoomService_DeleteRoom_FullMethodName,
	),
	RequireAtLeastStaff(
		genuser.UserService_SearchForUser_FullMethodName,
		genroom.RoomService_WatchRooms_FullMethodName,
	),
}
```
- **`RequireAtLeastStaff`** also allows everyone higher, so doctors and admins too. There is one for `Guest`, `Staff`, `Doctor`, and `Admin`. Use these unless you have a reason not to.
- **`RequireStaff`** only allows staff, and refuses doctors and admins. There is one for `Staff`, `Doctor`, and `Admin`.
- `allOf` is every request of a service, including ones that are added later.

Privileges are read from the database for every request, so changing them works right away. Streams are only checked when they start, so one that needs privileges has to end itself when they are lowered. `WatchRooms`, `WatchMicrophoneServers`, and `StreamAudio` do that with `PermissionDenied`.

## Streams
`WatchSessions`, `WatchMyDetails`, `WatchRooms`, `WatchTranscription`, and `WatchMicrophoneServers` send the current state right away, then again every time it changes. They use a MongoDB change stream, which is why MongoDB has to be a replica set. It only gets changes to that user, and for the last three also to the rooms, transcriptions, or microphone servers. `WatchTranscription` only sends the text that is new after the first time. `StreamAudio` sends audio instead, but uses a change stream in the same way to know when it has to end. See [Listening](#listening).

- **Ending:** The interceptor only checks the session when a stream starts. After that, the stream ends itself with `Unauthenticated` when the user is logged out or no longer active, or when the session expires.
- **Expired sessions:** `WatchSessions` removes the expired sessions of its user every `WATCH_SESSIONS_POLLING_PERIOD_S`. Removing one is a change, so the new list is sent.
- **Order of sessions:** The ones that expire first are at the top, then sorted by UUID.
- **New streams:** Use `watchWhileLoggedIn` in `src/service/watch.go`, and give it the other collections to watch. It ends the stream with the session, and only needs one change stream for everything.
- **Limit:** All users together can have `MAX_OPEN_STREAMS` open, and someone who listens to a microphone counts too. Every stream has one change stream. A change stream keeps a database connection busy, so the connection pool is always 100 bigger than this. That leaves room for the other requests.

## Errors
Most problems are sent in the response as a `Problem`, from `util/problem.proto`:
| Part | Purpose |
| --- | --- |
| `problem_type` | What kind of problem it is |
| `message` | Can be shown to the user |
| `field` | The field of the request it's about, as a `Field` enum. Not set if it isn't about one. |

| Type | Meaning |
| --- | --- |
| `INVALID_INPUT` | A field is missing or isn't allowed, or the username, user code, or password is wrong |
| `NOT_FOUND` | The user, session, room, microphone, or microphone server doesn't exist |
| `UNAVAILABLE` | The request was fine, but it can't be done. For example, the username is taken, the user is locked out, or the microphone server is offline. |
| `SERVER_ERROR` | Something is wrong on our side, usually the database. Never has a field. |

### Fields
Clients use `field` to show a problem next to the right input, so always set it if the problem is about something in the request.

- **Names:** The same as the field in the request, so `user_code` is `USER_CODE`. Requests share them: `PASSWORD` is used by `RegisterUser`, `Login`, and `ChangeUserPassword`.
- **No field:** Leave it out if no single field is the problem, like `SERVER_ERROR` or having too many sessions. `NO_FIELD` is only there because protos need a 0, so never send it.
- **More than one:** Invalid fields are all returned at once, with a problem for each. The exception is `UserAdmin`, where an invalid `user_uuid` is returned by itself, because people don't type those. The same goes for `room_uuid`. If a problem is about a combination of fields, send it once for each of them. For example, a failed login is sent for both `USERNAME` and `PASSWORD`, so nobody can tell which one was wrong.
- **In clients:** Show problems without a field, or with one that has no input on the screen, as a general message.

### Statuses
Requests that are refused, streams that end, and searches that fail return a gRPC status instead. The message can be shown to the user.
| Status | Meaning |
| --- | --- |
| `Unauthenticated` | The session token is missing, wrong, or expired. Log in again. |
| `PermissionDenied` | The user doesn't have the privileges for this |
| `ResourceExhausted` | Too many open streams, here or on the microphone server |
| `InvalidArgument` | The search is too long, or a UUID in `StreamAudio` isn't valid |
| `NotFound` | Only for `StreamAudio`. The microphone server doesn't exist or was deleted, or the microphone isn't plugged in. |
| `Unavailable` | The database had a problem. The session may still be valid, so try again later. For `StreamAudio`, also that the microphone server is offline, the microphone can't be used, or the client is too slow. |

Database errors, and errors from the connection to a microphone server, are only logged and never sent to the client.

## Database
| Collection | What's in it |
| --- | --- |
| `users` | Users, with their sessions |
| `rooms` | Rooms, and which microphone each one uses |
| `transcriptions` | What was said in the rooms, see [Recording](#recording) |
| `microphone_servers` | Microphone servers, with the microphones that were available the last time they sent them |

The indexes are made when the server starts.

- Enums are saved as their name, like `"DOCTOR"`, and UUIDs as binary. `src/model/registry.go` does the conversion, so use the Go types in queries, not strings.
- Never add an index that expires documents (TTL) to `users`. It would delete the whole user, not only their session.

### The account of the server
The server has its own MongoDB account, which only has the `readWrite` role on the database in `MONGO_DB`. That way, a leaked password can't be used to touch anything else. In development, the healthcheck in `local-dev/docker-compose.yaml` makes it. Everywhere else, make it once as root:
```js
db.getSiblingDB("admin").createUser({
  user: "<MONGO_USERNAME>",
  pwd: passwordPrompt(),
  roles: [{ role: "readWrite", db: "<MONGO_DB>" }],
})
```
Never give the root account to the server. The tests do use it, because they make and drop their own databases.

## Configuration
Everything is set with environment variables, and all of them are required except `SERVER_GRPC_IP`, `MONGO_DIRECT`, and the ones for the first admin. The ones for development are in `local-dev/env`.

The server checks them when it starts, and stops if a number is out of range. New ones need a check in `getProblems` in `src/config/server_config.go`.

| Variable | Development | Purpose |
| --- | --- | --- |
| `SERVER_GRPC_PORT` | 50051 | Port to listen on |
| `SERVER_GRPC_IP` | | IP to listen on. All of them if it isn't set. |
| `AI_URL` | http://transcription-ai:50051 | Where [transcription-ai](https://github.com/clintonveterinaryclinic/transcription-ai) is |
| `MAX_RECORDINGS` | 4 | Max number of rooms that can be recorded at once, at most 20. `AI_MAX_STREAMS` of `transcription-ai` has to be higher. |
| `MONGO_REPLICA_URIS` | mongodb:27017 | Comma separated `host:port` list |
| `MONGO_REPLICA_SET` | rs0 | Name of the replica set |
| `MONGO_DIRECT` | | `true` to only connect to the host in `MONGO_REPLICA_URIS`, see [below](#running-outside-of-the-dev-container). Needs exactly one host. |
| `MONGO_DB` | transcription | Name of the database |
| `MONGO_USERNAME`, `MONGO_PASSWORD` | See `db.env` | [Account](#the-account-of-the-server) for MongoDB |
| `FIRST_ADMIN_USERNAME`, `FIRST_ADMIN_PASSWORD` | admin, password | [Made when the server starts](#making-the-first-admin) if there are no admins |
| `MONGO_PING_TIMEOUT_SECONDS` | 10 | How long to wait for MongoDB when starting |
| `SERVER_PASSWORD_COST` | 10 | bcrypt cost, 4 to 31. Each step takes twice as long. |
| `USERNAME_MIN_LEN`, `USERNAME_MAX_LEN` | 3, 32 | Length of usernames |
| `FIRSTNAME_MIN_LEN`, `FIRSTNAME_MAX_LEN` | 1, 32 | Length of first names |
| `LASTNAME_MIN_LEN`, `LASTNAME_MAX_LEN` | 1, 32 | Length of last names |
| `ALIAS_MIN_LEN`, `ALIAS_MAX_LEN` | 1, 32 | Length of aliases |
| `PASSWORD_MIN_LEN`, `PASSWORD_MAX_LEN` | 8, 32 | Length of passwords. bcrypt can't do more than 72. |
| `ROOM_NAME_MIN_LEN`, `ROOM_NAME_MAX_LEN` | 1, 32 | Length of room names |
| `MICROPHONE_SERVER_NAME_MIN_LEN`, `MICROPHONE_SERVER_NAME_MAX_LEN` | 1, 32 | Length of the names of microphone servers |
| `USER_CODE_MIN`, `USER_CODE_MAX` | 1, 9999 | Range of user codes |
| `USER_SEARCH_MAX_RESULTS` | 50 | Max number of users a search returns |
| `USER_SEARCH_MAX_LEN` | 100 | Longest search that is allowed, in characters |
| `MAX_SESSIONS` | 5 | Max number of sessions per user |
| `MAX_PASSWORD_ATTEMPTS` | 5 | Wrong passwords in a row before a user is locked out |
| `SESSION_TOKEN_LEN` | 32 | Length of session tokens, at least 21 so they can't be guessed |
| `SESSION_LENGTH_SECONDS` | 604800 | How long a session lasts, 7 days |
| `WATCH_SESSIONS_POLLING_PERIOD_S` | 1 | How often `WatchSessions` removes expired sessions |
| `MAX_OPEN_STREAMS` | 500 | Max number of open streams, from all users together. At most 10,000, and MongoDB has to allow 100 more connections than this. |

### Running outside of the dev container
MongoDB is forwarded to port 8050, but the replica set tells clients to connect to `mongodb:27017`, which only exists inside of Docker. `MONGO_DIRECT` ignores that and stays on the host you give it:
```
set -a; . local-dev/env/common.env; . local-dev/env/server/server.env; . local-dev/env/server/db.env; set +a
export MONGO_REPLICA_URIS=127.0.0.1:8050 MONGO_DIRECT=true SERVER_GRPC_IP=127.0.0.1 SERVER_GRPC_PORT=8081 AI_URL=http://127.0.0.1:8083
go run .
```
Stop the dev container first, because it uses port 8081 too. Don't use this in production: if another member of the replica set becomes the primary, the server won't follow it.

## Deploying
The server doesn't encrypt anything. Without TLS, anyone on the network can read passwords and session tokens. **Don't use it outside of development until all of these are true:**
- [ ] A proxy that supports gRPC, like [Caddy](#caddy) or nginx, is in front of the server and does the TLS.
- [ ] Clients connect to the proxy with `https://`. The app only uses TLS if the host starts with that.
- [ ] The server can't be reached without the proxy. If they are on the same computer, set `SERVER_GRPC_IP=127.0.0.1`. Otherwise, the network between them has to be private and trusted.
- [ ] The proxy doesn't close quiet streams. They can go hours without sending anything, and nginx stops them after 60 seconds by default (`grpc_read_timeout`).
- [ ] MongoDB can't be reached from outside, and doesn't use the passwords from `db.env`.
- [ ] The server uses [its own MongoDB account](#the-account-of-the-server), not root.
- [ ] `FIRST_ADMIN_USERNAME` and `FIRST_ADMIN_PASSWORD` are [removed](#making-the-first-admin) after the first start.

To check the first three, connect from another computer. `https://` has to work through the proxy, and the server's own port has to be closed.

### Caddy
This is enough for a server on the same computer. `h2c` is needed because gRPC only works with HTTP/2:
```
transcription.example.com {
	reverse_proxy h2c://127.0.0.1:50051
}
```
Caddy gets the certificate by itself. Clients then connect to `https://transcription.example.com`.

## Tests
Run these in a dev container terminal, with the databases started:
```
set -a; . local-dev/env/common.env; . local-dev/env/server/server.env; . local-dev/env/server/db.env; set +a
go test ./...
```
The repository, login, admin, search, room, recording, microphone server, and listening tests use a real MongoDB. Each one makes its own database and drops it afterwards, so they never touch your development data. They are skipped if the env files aren't loaded.

`TestMethodPrivileges` has a list of every request and who can use it. It fails if a request is missing, so a new one can't be left open by accident.

The tests for listening use a fake microphone server, and one of them goes through the interceptors and a real connection. Use `go test -race` after changing something there.

There are no tests for the rest of logging in or most of the handlers yet.

## Adding a request
1. Add it to a proto in `local-dev/proto`, and run `apply` to regenerate the Go code.
2. Add the query to `src/repository`, the logic to `src/service`, and the handler to `src/grpc`.
3. If a problem can be about a new field, add it to `Field` in `util/problem.proto`. See [Fields](#fields).
4. If it's a new service, register it in `main.go`.
5. Decide who can use it, and add it to `wantPrivileges` in `src/grpc/permissions_test.go`.
6. Add a request to `local-dev/bruno`, and describe it in its docs.
7. Update the table in [Requests](#requests).

Requests need a session unless you add them to `isPublic`. Everyone who is logged in can use them, unless you add them to `requirements` or they are in `UserAdmin` or `MicrophoneAdmin`. See [Permissions](#permissions).

`local-dev` is its own repo, so commit and push the changes there too.

## Known limitations
- The server can't encrypt connections by itself, see [Deploying](#deploying).
- Anyone who knows a username or user code can lock that user out by using wrong passwords. If the only admin is locked out, set their `password_attempts` to 0 in the database.
- Disabled and deleted users are told that their account hasn't been approved yet when they log in.
- The last admin can disable themselves. That can only be undone in the database.
- One user can use up all the open streams. There is no limit per user.
- The user code can't be changed after registering, except in the database.
- Transcriptions can't be deleted, except in the database.
