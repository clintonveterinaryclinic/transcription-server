# Transcription Server
Server for interacting with users and coordinating recordings and transcriptions. Written in Go, using gRPC and MongoDB.

It records what is said in a room as text. The microphones are on [transcription-microphone](https://github.com/clintonveterinaryclinic/transcription-microphone) servers, and [transcription-ai](https://github.com/clintonveterinaryclinic/transcription-ai) turns the speech into text. Users can ask an AI about it in a chat.

- [Getting started](#getting-started)
- [Project layout](#project-layout)
- [Requests](#requests)
- [Users](#users)
- [Rooms](#rooms)
- [Microphone servers](#microphone-servers)
- [Recording](#recording)
- [Webhooks](#webhooks)
- [Chats](#chats)
- [Question trees](#question-trees)
- [Analyses](#analyses)
- [Sessions](#sessions)
- [API keys](#api-keys)
- [Interceptors](#interceptors)
- [Permissions](#permissions)
- [Streams](#streams)
- [Errors](#errors)
- [Database](#database)
- [Configuration](#configuration)
- [Deploying](#deploying)
- [Installing it as a service](#installing-it-as-a-service)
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
| `src/httpserver` | The HTTP server, for [webhooks](#webhooks) |
| `src/service` | What each request does: validation, permissions, and making the response |
| `src/repository` | Every database query |
| `src/model` | What is stored in the database, and how types like enums are stored |
| `src/microphoneclient` | Stays connected to the microphone servers, and sends them requests |
| `src/recorder` | Records the rooms that should be recording, and saves the text |
| `src/answerer` | Gets the answers for the chats that need one, and saves them |
| `src/analyzer` | Gets the answers for the analyses that are running, and saves them |
| `src/jobs` | Does what is waiting in the database, and tries again if it fails. For chats and analyses. |
| `src/drafts` | Keeps text in memory that isn't finished yet |
| `src/aiclient` | Sends audio, chats, and questions to `transcription-ai`, and gets the text and answers |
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
| `ApiKeyService` | `CreateApiKey` | Logged in, not with an API key | Makes an [API key](#api-keys) for yourself |
| | `GetThisApiKeyDetails` | Only API keys | The API key this request was made with, and how long it still works |
| | `WatchApiKeys` | Logged in | Streams your API keys |
| | `PauseApiKey` | Logged in | Stops one of your API keys from working, until it's resumed |
| | `PauseAllApiKeys` | Logged in | Pauses all of your API keys |
| | `ResumeApiKey` | Logged in, not with an API key | Lets a paused API key work again |
| | `DeleteApiKey` | Logged in | Deletes one of your API keys |
| | `DeleteAllApiKeys` | Logged in | Deletes all of your API keys |
| `SessionAdmin` | `WatchSessions` | `ADMIN` | Streams the active sessions of everyone, grouped by user |
| | `LogoutSession` | `ADMIN` | Ends one session of a user |
| | `LogoutUser` | `ADMIN` | Ends all sessions of a user |
| `ApiKeyAdmin` | `WatchApiKeys` | `ADMIN` | Streams the API keys of everyone, and whose they are |
| | `PauseApiKey` | `ADMIN` | Pauses an API key of anyone |
| | `PauseAllApiKeys` | `ADMIN` | Pauses the API keys of everyone |
| | `ResumeApiKey` | `ADMIN`, not with an API key | Lets a paused API key of anyone work again |
| | `DeleteApiKey` | `ADMIN` | Deletes an API key of anyone |
| | `DeleteAllApiKeys` | `ADMIN` | Deletes the API keys of everyone |
| `UserService` | `WatchMyDetails` | Logged in | Streams your details |
| | `UpdateMyDetails` | Logged in | Changes your first name, last name, alias, or [LLM context](#llm-context) |
| | `SearchForUser` | `STAFF` and up | Finds active users. Admins find users in every state. |
| `UserAdmin` | `SearchForUser` | `ADMIN` | Finds users in every state |
| | `RegisterUser` | `ADMIN`, not with an API key | Adds a new user, who can log in right away |
| | `UpdateUser` | `ADMIN` | Changes the first name, last name, or alias of a user |
| | `ChangeUserPassword` | `ADMIN`, not with an API key | Changes a password, and logs the user out everywhere |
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
| `ChatService` | `StartChat` | `STAFF` and up | Starts a chat about a transcription, with the first message |
| | `SendMessage` | `STAFF` and up | Sends another message in your own chat |
| | `RetryAnswer` | `STAFF` and up | Asks for an answer again, after the AI gave up |
| | `GetChats` | `STAFF` and up | Your chats that changed last, 50 at a time. Admins can get the ones of everyone. |
| | `WatchChat` | `STAFF` and up | Streams one of your chats, live. Admins can watch all of them. |
| `TreeService` | `WatchTrees` | Logged in | Streams the question trees of everyone, without their questions |
| | `GetTree` | Logged in | A question tree with its questions |
| | `AddTree` | `DOCTOR` and up | Adds a question tree to your library |
| | `CopyTree` | `DOCTOR` and up | Copies a question tree of anyone to your library |
| | `EditTree` | `DOCTOR` and up | Changes your own question tree |
| | `DeleteTree` | `DOCTOR` and up | Deletes your own question tree |
| `AnalysisService` | `StartAnalysis` | `STAFF` and up | Starts answering the questions of a tree from a transcription |
| | `RetryAnalysis` | `STAFF` and up | Starts an analysis again, after the AI gave up |
| | `CorrectAnswer` | `DOCTOR` and up | Replaces an answer of the AI, see [Corrections](#corrections) |
| | `AnalyzeAgain` | `DOCTOR` and up | Answers everything again, except for what was corrected |
| | `GetAnalyses` | `STAFF` and up | The analyses of a transcription, without their questions |
| | `WatchAnalysis` | `STAFF` and up | Streams an analysis, live |
| `WebhookAdmin` | `WatchWebhooks` | `ADMIN` | Streams every webhook, and when it was last called |
| | `AddWebhook` | `ADMIN` | Adds a webhook, which works right away |
| | `EditWebhook` | `ADMIN` | Changes the room or action of a webhook, or disables it |
| | `DeleteWebhook` | `ADMIN` | Deletes a webhook from the database |
| `MicrophoneAdmin` | `WatchMicrophoneServers` | `ADMIN` | Streams every microphone server, with its microphones and if it's online |
| | `AddMicrophoneServer` | `ADMIN` | Adds a microphone server |
| | `EditMicrophoneServer` | `ADMIN` | Changes the name or URL of a microphone server |
| | `DeleteMicrophoneServer` | `ADMIN` | Deletes a microphone server, and removes its microphones from their rooms |
| | `UpdateMicrophoneSettings` | `ADMIN` | Changes the gain, high pass, or low pass of a microphone |
| | `StreamAudio` | `ADMIN` | Streams the audio of a microphone, to listen to it |

Everything also works with an [API key](#api-keys) of a user who can do it, unless the table says something else or it's in `Auth`.

`WatchSessions`, `WatchApiKeys`, `WatchMyDetails`, `WatchRooms`, `WatchTranscription`, `WatchChat`, `WatchTrees`, `WatchAnalysis`, `WatchWebhooks`, `WatchMicrophoneServers`, and `StreamAudio` are server streams, everything else is unary. All of them have a request in Bruno.

Calling a webhook isn't in this table, because that's normal HTTP. See [Webhooks](#webhooks).

Update and edit requests only change the fields that are sent. Sending a blank alias, LLM context, or description of a tree, or an empty microphone for a room, removes it.

## Users
**Username:** Unique, and can't be changed. Saved trimmed and in lowercase, so logging in isn't case sensitive.

**User code:** Optional number that can be used to log in instead of the username. Also unique.

**Password:** Only letters, numbers, and special characters, without spaces. Saved as a bcrypt hash.

**Password attempts:** After `MAX_PASSWORD_ATTEMPTS` wrong passwords in a row, nobody can log in as that user until an admin uses `ResetPasswordAttempts` or `ChangeUserPassword`. Devices that are already logged in stay logged in. The right password sets the count back to 0.

**State:** Only `ACTIVE` users can log in, which new users start in. The others are `PENDING_APPROVAL`, `DISABLED`, and `DELETED`. Deleted users stay in the database, but their [API keys](#api-keys) don't.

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

**Deleting:** Permanent, unlike users. Not possible while the room is being recorded. A transcription copies the name of its room when it starts, so old ones still show where they were made. [Webhooks](#webhooks) of the room stay, but don't work until an admin picks another room.

## Microphone servers
Computers with microphones, that run [transcription-microphone](https://github.com/clintonveterinaryclinic/transcription-microphone). This server is the client, and uses the requests in `local-dev/proto/cvc/transcription/backend/microphone`. Admins add them, and this server stays connected to each one and saves which microphones they have.

| Field | Purpose |
| --- | --- |
| `_id` | UUID, generated when the server is added |
| `name` | Human readable. Unique. |
| `url` | Where to connect to it, like `http://10.0.0.5:50051` or `https://microphones.example.com`. Unique. `https` uses TLS. Without a port, it's 80 or 443. Always saved in lowercase and without the default port, see `NormalizeURL`. |
| `microphones` | The ones that were available the last time it sent them, each with a `microphone_uuid`, `port`, `name`, and `settings`. Replaced as a whole every time. |
| `online` | If this server is connected to it right now |

For demos, [transcription-fake-microphone](https://github.com/clintonveterinaryclinic/transcription-fake-microphone) plays audio files instead.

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

- **Ending:** It ends with the session or API key, and with the admin privileges, like the [other streams](#streams), and also when the microphone server is deleted or gets another URL.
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
| `started_by` | UUID, username, and full name of the user who started it. The username is unique and never changes, the name is what it was then. For a [webhook](#webhooks), only the name is set. |
| `started`, `stopped` | Unix timestamps in seconds |
| `state` | `RECORDING`, `PAUSED`, or `STOPPED` |
| `length_ms`, `resumed_ms` | How long it was recording before it was last resumed, and when that was. Pauses don't count. |
| `problem` | Why nothing is transcribed right now, like a microphone that is unplugged |
| `chunks` | The text. Each one has a `time_diff_ms`, which is when it was said since the start, and its `text`. |

**How it works:** Requests only change the database. `Recorder` in `src/recorder` watches the collection, and streams the audio of every room that should be recording from its microphone server to `transcription-ai`. The text that comes back is added to `chunks`. So recording goes on when the app is closed, and after this server restarts.

- **Drafts:** What is being said right now is only kept in memory, and sent to everyone who watches. It becomes a chunk when the sentence is done.
- **Pausing and stopping:** The microphone is closed right away. What was already said is still transcribed, which can take a few seconds. The server always waits for that, however long it takes. It only gives up if `transcription-ai` is stuck and sends nothing for 5 minutes.
- **Problems:** If the microphone or `transcription-ai` doesn't work, it tries again every 3 seconds, and `problem` says why. What is said in the meantime is lost, but the times of the text after it are right.
- **Order:** Chunks are saved in the order they were transcribed. Around a pause that can be different from when they were said, so sort them by `time_diff_ms`.
- **Limit:** At most `MAX_RECORDINGS` rooms at once, also counting the ones that are paused. If two rooms start at exactly the same time, there can be one more.
- **One server:** Only run one of this server on a database. A second one would record everything twice, and drafts are only on the server that made them.

`transcription-ai` has no login and nothing is encrypted by itself, so only this server should be able to connect to it. `AI_URL` can be `https`, the same as the [microphone servers](#microphone-servers).

## Webhooks
Other programs can start, pause, or stop recording in a room with an HTTP request, like a button on the wall. It doesn't need a session or gRPC:
```
curl -X POST https://transcription.example.com/webhook/<uuid>
```
Admins manage them with `WebhookAdmin`. Every webhook does one thing in one room.

Every webhook is a document in the `webhooks` collection:
| Field | Purpose |
| --- | --- |
| `_id` | UUID, generated when it's added, and the end of the URL |
| `state` | `ACTIVE` or `DISABLED` |
| `action` | The `room_uuid`, and the `verb`: `START`, `PAUSE`, or `STOP` |
| `last_call` | The last time it was called: the `time`, a copy of the `action` and the `room_name`, and the `problem` if it didn't work. Calls while it's disabled don't count. |

**Actions:** They do the same as the requests of `TranscriptionService`, so everything in [Recording](#recording) is true for them too.
| Verb | Not recording | Recording | Paused |
| --- | --- | --- | --- |
| `START` | Starts | Nothing | Goes on |
| `PAUSE` | 409 | Pauses | Nothing |
| `STOP` | Nothing | Stops | Stops |

**Stopping:** The answer comes right away. What was already said is still transcribed after that, the same as when someone stops it in the app.

**Answers:** Plain text, `OK` or what is wrong.
| Status | Meaning |
| --- | --- |
| 200 | The room is now how the webhook wants it, also if it already was |
| 404 | The webhook or its room doesn't exist |
| 405 | It wasn't a `POST`. Other methods don't work, because some programs open every link they see, and that would start a recording. |
| 409 | It can't be done right now. For example, the webhook is disabled, or the microphone is offline. |
| 503 | The database has a problem. Try again later. |

**The URL is the password.** Everyone who knows it can use the webhook, so it's never logged here. Use `https`, and don't log paths in the proxy. If someone else got it, delete the webhook and add a new one.

## Chats
Everyone from staff up can ask an LLM about a transcription. **The answers can be wrong**, so clients have to tell the user. What is in a chat is never logged.

Every chat is a document in the `conversations` collection:
| Field | Purpose |
| --- | --- |
| `_id` | UUID, generated when it's started |
| `user_uuid`, `username` | The owner. The username is copied, it's unique and never changes. |
| `transcription_uuid`, `room_name` | The transcription it's about, and a copy of the name of its room |
| `title` | The start of the first message, at most 80 characters |
| `created`, `updated` | Unix timestamps in seconds. Updated is when the last message or answer was added. |
| `state` | `ANSWERING` until there is an answer, and then `READY` |
| `turn` | How many times the AI was asked for an answer. An answer is only saved if this is still the same, so a message never gets two. |
| `problem` | Why there is no answer to the last message |
| `chunks` | The conversation. Each one has an `actor`, which is `USER`, `CONTEXT`, or `AI`, its `text`, and its `time`. Only added to. |

**Starting:** Only after the recording was stopped, and all of its text is saved. That can take a few seconds. The chat starts with `CONTEXT`: the whole transcription, with the time of every line, and the LLM context of the user if they have one. Both are copied, so changing them later doesn't change old chats. After that comes the first message.

**Who can see it:** Users only see their own chats. Admins can read all of them, but only the owner can send messages. For everyone else, the chat doesn't exist.

**How it works:** Requests only change the database. `Answerer` in `src/answerer` watches the collection, and sends every chat that is `ANSWERING` to `transcription-ai`, which gets all of it every time. So the answer is finished and saved when the app is closed, and asked again after this server restarts.

- **Drafts:** What there is of an answer is only kept in memory, and sent to everyone who watches at most 10 times a second. It's saved when it's complete.
- **Problems:** If it doesn't work, it tries again every 3 seconds, and `problem` says why. After 5 times it gives up: the chat is `READY` again, but still has its `problem`. If the chat is too long for the model, it gives up right away. The user can use `RetryAnswer`, or send something else.
- **Waiting:** An answer can take 10 minutes, with the time that it waits for other chats. After that it counts as a problem.
- **One at a time:** A message can't be sent while the AI is still answering in that chat.

### LLM context
What users want the AI to know about themselves, like what they do or how they like their notes. They write it with `UpdateMyDetails`, and it's saved as `llm_context` in their user. Only used for chats that are started after that.

It isn't in `User`, because others can search for those. Only `WatchMyDetails` sends it. Admins can read it in the chats of that user.

## Question trees
The questions of an exam, for [answering them](#analyses) from a transcription. Every user has their own library of them. Everyone who is logged in can see all of them. Doctors and up can make their own, and copy the ones of others to change them. Only the owner can change or delete a tree, so admins can't either.

Every tree is a document in the `question_trees` collection:
| Field | Purpose |
| --- | --- |
| `_id` | UUID, generated when it's added |
| `owner_uuid`, `owner_username` | Whose library it's in. The username is copied, it's unique and never changes. |
| `name` | Human readable. Doesn't have to be unique. |
| `description` | Optional |
| `updated` | Unix timestamp in seconds of the last change |
| `is_favorite` | If the owner wants it to be first. Others don't get to see it, and changing it doesn't change `updated`. |
| `question_count` | How many questions it has, so the list doesn't need to read them |
| `questions` | The tree |

Questions and options take turns:
- A **question** has a `text`, and a list of `options`. One of them is picked. Without options it's an open question, that gets an answer in words.
- An **option** has a `text`, and a list of `questions` that are only asked if it's picked.
- **`not_mentioned`** is a list of questions that are only asked if the answer wasn't mentioned, so none of the options is picked.
- **Yes or no** is a question with the options `Yes` and `No`. The app doesn't use `not_mentioned` for those.

```
What kind of animal is it?
├── Dog
│   └── Was it walked today?
│       ├── Yes
│       └── No
├── Cat
│   └── Does it go outside?
│       ├── Yes
│       └── No
├── Something else
│   └── What is it?
└── (not mentioned)
    └── What is the name of the animal?
What was the weight?
```
A question has 2 to 20 options or none, and they have to be different. There can be 500 questions in a tree, and 10 levels of them. The limits are in `src/model/tree/tree.go`. That something wasn't mentioned is always possible, so it doesn't need an option. Something that isn't in the list does, like "Something else".

- **Favorites** are only for your own trees. To have one of someone else as a favorite, copy it first.
- **Copies** are separate. Changing or deleting the original doesn't change them.
- **Lower privileges:** Someone who is no longer a doctor keeps their trees, but can't change them anymore. Others can still copy them.
- **Two devices:** If the owner changes the same tree on two devices, the last one to save wins.

## Analyses
Everyone from staff up can have the questions of a tree answered from a transcription. The goal is to write medical notes faster. **The answers can be wrong**, so clients have to tell the user. What was said, asked, or answered is never logged.

Every analysis is a document in the `analyses` collection:
| Field | Purpose |
| --- | --- |
| `_id` | UUID, generated when it's started |
| `user_uuid`, `username` | Who started it. Everyone from staff up can see it, like the transcription itself. |
| `transcription_uuid` | What it's about |
| `tree_uuid`, `tree_name`, `questions` | A copy of the tree, so changing or deleting the tree doesn't change the analysis |
| `created` | Unix timestamp in seconds |
| `state` | `RUNNING`, `DONE`, or `FAILED` |
| `turn` | How many times it was started or corrected. The AI's answers are only saved if this is still the same. |
| `problem` | Why it doesn't go on. Empty if nothing is wrong. |
| `answers` | By the number of the question in the tree, from top to bottom. Each one has the index of an `option`, or a `text`. With neither, it wasn't mentioned. `confidence` is how sure the AI is, from 0 to 1, and only for questions with options. `corrected_by` is the username of who corrected it. Corrected answers have no `confidence`. |

**Starting:** Only after the recording was stopped and all of its text is saved, the same as for [chats](#chats).

**How it works:** Requests only change the database. `src/analyzer` watches the collection, and sends every analysis that is `RUNNING` to `transcription-ai`. That one asks as much as possible at once, and sends every answer as soon as it's there. They are saved right away. It also gets the answers that are there already, so it doesn't ask those again.

- **Follow-ups:** `WatchAnalysis` only sends questions that apply. A question that follows an option is added when that option is picked.
- **Problems:** The same as for chats. It tries again every 3 seconds, and after 5 times it's `FAILED`. Anyone from staff up can start it again with `RetryAnalysis`.
- **Waiting:** Transcribing goes first, so an analysis can take longer while rooms are recorded. After an hour it counts as a problem.
- **Restarts:** Analyses that are `RUNNING` go on after the server restarts. Answers that were saved are kept.

### Corrections
Doctors and up can correct every answer with `CorrectAnswer`, in the analyses of everyone. Staff can only see them. The new answer is one of the options, a text of up to 2000 characters for an open question, or not mentioned.

- **Which questions:** Only ones that apply, also if they have no answer yet. It works while the AI is still answering too, and after it failed.
- **Answers below it are thrown out:** They followed an answer that was wrong. That goes for every level below it, and **also for answers that were corrected**. They don't come back when the answer is changed back.
- **The same answer** throws out nothing. It's only marked as corrected.
- **What happens next:** The AI answers the questions that apply now and have no answer. It gets the corrected answers, and never changes them. Other questions aren't asked again. If nothing is left to ask, it's `DONE` right away.
- **Everything again:** `AnalyzeAgain` works when it's `DONE`. It keeps corrected answers and the ones above them, because whoever corrected an answer agreed with what it follows. All others are thrown out and asked again.
- **At the same time:** Every correction is a new `turn`. So the AI can't save answers from before it, and when two people correct something at once, the second one is applied to the result of the first.

## Sessions
Logging in returns a session token. Send it in the `x-session-token` metadata of every request, except the ones in `NoAuth` and `GetVersion`. Devices and programs can use an [API key](#api-keys) instead.

- Only a SHA-256 hash of the token is saved, so the token can't be read from the database.
- Sessions are saved inside their user. That way, checking the session limit and adding the session is one atomic update.
- A user can have `MAX_SESSIONS` sessions. After that, they have to log out somewhere before they can log in again.
- An expired session can't be used, even if it's still in the database. They are removed when the user logs in, while they have a `WatchSessions` stream open, and while an admin has the one of `SessionAdmin` open.
- `is_this_session` marks the session that a request was made with.
- **Admins** can see and end the sessions of everyone with `SessionAdmin`, also the ones of other admins. That doesn't touch their [API keys](#api-keys), and they can log in again. To stop that, change their state too.
- If the password or state changes while someone is logging in, they don't get a session.

## API keys
Let a device or program make requests without logging in, like a button in an exam room. Everyone can make some for themselves. An API key belongs to a user, and can do what that user can do right now.

Send it in the `x-api-key` metadata, instead of `x-session-token`:
```
<uuid of the API key>.<secret>
```
A request with both, or with more than one of either, ends with `Unauthenticated`.

They are saved inside their user, in `api_keys`:
| Field | Purpose |
| --- | --- |
| `api_key_uuid` | UUID, generated when it's made. Isn't secret. Has a unique index, which is how the user is found. |
| `name`, `description` | Human readable. The description is optional. |
| `state` | `ACTIVE` or `PAUSED` |
| `hashed_secret` | bcrypt hash of the secret, with the same cost as passwords. Has an index. |
| `created` | Unix timestamp in seconds |
| `expiration` | Unix timestamp in seconds. Missing if it never expires. |

- **The key itself** is only in the response of `CreateApiKey`. It can't be found out later, so someone who loses it has to make a new one. The secret only has letters and numbers, so it works in scripts and config files.
- **Why the UUID is in it:** A bcrypt hash can't be searched for, because every hash of the same secret is different.
- **Limit:** A user can have `MAX_API_KEYS`. Paused and expired ones count too.
- **What they can't do:** Make or resume API keys, and everything in `Auth`. They get `PermissionDenied`.
- **When they work:** Only while they are active and not expired, and their owner is `ACTIVE`. That's read from the database for every request. The client gets the same answer for everything that is wrong, and the reason is in the logs of the server.
- **Expired ones** stay in the list until someone deletes them. They can be paused and resumed, but still don't work.
- **Changes to the user:** A new password doesn't change the API keys. Deleting the user deletes them. Disabling the user doesn't, so they work again when the user is active again.
- **Admins** can see, pause, resume, and delete the ones of everyone with `ApiKeyAdmin`. They can't make them for others, or see the key.
- **Logs:** Every request with an API key is logged with its UUID and its user. The key is never logged.

**Speed:** bcrypt is slow on purpose, about 50 ms with a cost of 10. So the server remembers in memory which secrets were right, as their SHA-256 with the bcrypt hash that they belong to. Usually only the first request after a restart needs bcrypt. Everything else is still checked every time. Wrong secrets are never remembered, and at most 10,000 right ones are. See `secretCache` in `src/service/api_key_auth.go`.

## Interceptors
These run before every request, in this order. If one refuses, the request stops there.
1. **Session or API key:** Finds the user from the session token or API key. Handlers can get both with `grpcimpl.GetAuthInfo(ctx)`.
2. **Permissions:** Checks that the user has the privileges for this request, and if it can be made with an API key. See [below](#permissions).
3. **Stream limit:** Checks that there aren't too many open streams, only for streams.

New requests need a session or API key by default. The exceptions are in `isPublic` in `src/grpc/interceptor.go`.

## Permissions
Requests that need more than being logged in are listed in `requirements` in `src/grpc/permissions.go`:
```go
var requirements = []Requirement{
	RequireSession(allOf(genauth.Auth_ServiceDesc)),
	RequireSession(
		genapikey.ApiKeyService_CreateApiKey_FullMethodName,
		genapikey.ApiKeyService_ResumeApiKey_FullMethodName,
		genapikey.ApiKeyAdmin_ResumeApiKey_FullMethodName,
	),
	// Otherwise the API key of an admin could be used to log in, and then to make more
	RequireSession(
		genuser.UserAdmin_RegisterUser_FullMethodName,
		genuser.UserAdmin_ChangeUserPassword_FullMethodName,
	),
	RequireAPIKey(genapikey.ApiKeyService_GetThisApiKeyDetails_FullMethodName),
	RequireAtLeastAdmin(allOf(genapikey.ApiKeyAdmin_ServiceDesc)),
	RequireAtLeastAdmin(allOf(genauth.SessionAdmin_ServiceDesc)),
	RequireAtLeastAdmin(allOf(genuser.UserAdmin_ServiceDesc)),
	RequireAtLeastAdmin(allOf(genmicrophone.MicrophoneAdmin_ServiceDesc)),
	RequireAtLeastAdmin(allOf(genwebhook.WebhookAdmin_ServiceDesc)),
	RequireAtLeastAdmin(
		genroom.RoomService_AddRoom_FullMethodName,
		genroom.RoomService_EditRoom_FullMethodName,
		genroom.RoomService_DeleteRoom_FullMethodName,
	),
	RequireAtLeastStaff(allOf(gentranscription.TranscriptionService_ServiceDesc)),
	RequireAtLeastStaff(allOf(genchat.ChatService_ServiceDesc)),
	RequireAtLeastStaff(allOf(genanalysis.AnalysisService_ServiceDesc)),
	RequireAtLeastDoctor(
		genanalysis.AnalysisService_CorrectAnswer_FullMethodName,
		genanalysis.AnalysisService_AnalyzeAgain_FullMethodName,
	),
	RequireAtLeastDoctor(
		gentree.TreeService_AddTree_FullMethodName,
		gentree.TreeService_CopyTree_FullMethodName,
		gentree.TreeService_EditTree_FullMethodName,
		gentree.TreeService_DeleteTree_FullMethodName,
	),
	RequireAtLeastStaff(
		genuser.UserService_SearchForUser_FullMethodName,
		genroom.RoomService_WatchRooms_FullMethodName,
	),
}
```
- **`RequireAtLeastStaff`** also allows everyone higher, so doctors and admins too. There is one for `Guest`, `Staff`, `Doctor`, and `Admin`. Use these unless you have a reason not to.
- **`RequireStaff`** only allows staff, and refuses doctors and admins. There is one for `Staff`, `Doctor`, and `Admin`.
- **`RequireSession`** refuses API keys. Use it for everything that needs the session. **`RequireAPIKey`** refuses sessions.
- `allOf` is every request of a service, including ones that are added later.
- A request that is listed more than once needs all of them.

Privileges are read from the database for every request, so changing them works right away. Streams are only checked when they start, so one that needs privileges has to end itself when they are lowered. `WatchRooms`, `WatchTranscription`, `WatchChat`, `WatchAnalysis`, `WatchWebhooks`, `WatchMicrophoneServers`, `StreamAudio`, `WatchApiKeys` of `ApiKeyAdmin`, and `WatchSessions` of `SessionAdmin` do that with `PermissionDenied`.

## Streams
`WatchSessions`, `WatchMyDetails`, `WatchRooms`, `WatchTranscription`, `WatchChat`, `WatchTrees`, `WatchAnalysis`, `WatchWebhooks`, `WatchMicrophoneServers`, and `WatchApiKeys` send the current state right away, then again every time it changes. They use a MongoDB change stream, which is why MongoDB has to be a replica set. It only gets changes to that user, and to the rooms, transcriptions, chats, question trees, analyses, webhooks, or microphone servers if it sends those. `WatchApiKeys` of `ApiKeyAdmin` and `WatchSessions` of `SessionAdmin` get the changes to every user. `WatchTranscription` and `WatchChat` only send the text that is new after the first time. `StreamAudio` sends audio instead, but uses a change stream in the same way to know when it has to end. See [Listening](#listening).

- **Ending:** The interceptor only checks the session or API key when a stream starts. After that, the stream ends itself with `Unauthenticated` when the user is logged out or no longer active, or when the session expires. With an API key, also when that is paused, deleted, or expired.
- **Expired sessions:** `WatchSessions` removes the expired sessions of its user every `WATCH_SESSIONS_POLLING_PERIOD_S`, and the one of `SessionAdmin` the ones of everyone. Removing one is a change, so the new list is sent.
- **Order of sessions:** The ones that expire first are at the top, then sorted by UUID.
- **New streams:** Use `watchWhileLoggedIn` in `src/service/watch.go`, and give it the other collections to watch. It ends the stream with the session or API key, and only needs one change stream for everything. For text that is added to, use `watchText`.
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
| `NOT_FOUND` | The user, session, API key, room, transcription, chat, question tree, analysis, webhook, microphone, or microphone server doesn't exist. Also for a chat of someone else, and in `ApiKeyService` for their API key. |
| `UNAVAILABLE` | The request was fine, but it can't be done. For example, the username is taken, the question tree belongs to someone else, the question of an analysis doesn't apply anymore, or the microphone server is offline. |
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
| `Unauthenticated` | The session token is missing, wrong, or expired, so log in again. Or the [API key](#api-keys) can't be used, or both were sent. |
| `PermissionDenied` | The user doesn't have the privileges for this, or it can't be done with an API key |
| `ResourceExhausted` | Too many open streams, here or on the microphone server |
| `InvalidArgument` | The search is too long, or a UUID in `StreamAudio`, `WatchTranscription`, `WatchChat`, or `WatchAnalysis` isn't valid |
| `NotFound` | For `StreamAudio`: the microphone server doesn't exist or was deleted, or the microphone isn't plugged in. For `WatchTranscription`, `WatchChat`, and `WatchAnalysis`: it doesn't exist, or it's a chat of someone else. |
| `Unavailable` | The database had a problem. The session or API key may still be valid, so try again later. For `StreamAudio`, also that the microphone server is offline, the microphone can't be used, or the client is too slow. |

Database errors, and errors from the connection to a microphone server, are only logged and never sent to the client.

## Database
| Collection | What's in it |
| --- | --- |
| `users` | Users, with their sessions and [API keys](#api-keys) |
| `rooms` | Rooms, and which microphone each one uses |
| `transcriptions` | What was said in the rooms, see [Recording](#recording) |
| `conversations` | Chats about the transcriptions, see [Chats](#chats) |
| `question_trees` | The libraries of [question trees](#question-trees). Has an index on `owner_uuid`. |
| `analyses` | Answers to the questions of a tree, see [Analyses](#analyses) |
| `webhooks` | [Webhooks](#webhooks), and when they were last called |
| `microphone_servers` | Microphone servers, with the microphones that were available the last time they sent them |

The indexes are made when the server starts.

- Enums are saved as their name, like `"DOCTOR"`, and UUIDs as binary. `src/model/registry.go` does the conversion, so use the Go types in queries, not strings.
- Never add an index that expires documents (TTL) to `users`. It would delete the whole user, not only their session or API key.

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
Everything is set with environment variables, and all of them are required except `SERVER_GRPC_IP`, `SERVER_HTTP_IP`, `MONGO_DIRECT`, and the ones for the first admin. The ones for development are in `local-dev/env`.

The server checks them when it starts, and stops if a number is out of range. New ones need a check in `getProblems` in `src/config/server_config.go`, and have to be added to `deploy/transcription-server.env`.

| Variable | Development | Purpose |
| --- | --- | --- |
| `SERVER_GRPC_PORT` | 50051 | Port to listen on |
| `SERVER_GRPC_IP` | | IP to listen on. All of them if it isn't set. |
| `SERVER_HTTP_PORT` | 8080 | Port for [webhooks](#webhooks) |
| `SERVER_HTTP_IP` | | IP to listen on for webhooks. All of them if it isn't set. |
| `WEBHOOK_URL` | http://localhost:8084 | Where other programs reach the HTTP server. The URLs of webhooks start with this. |
| `AI_URL` | http://transcription-ai:50051 | Where [transcription-ai](https://github.com/clintonveterinaryclinic/transcription-ai) is |
| `MAX_RECORDINGS` | 4 | Max number of rooms that can be recorded at once, at most 20. `AI_MAX_STREAMS` of `transcription-ai` has to be higher. |
| `MONGO_REPLICA_URIS` | mongodb:27017 | Comma separated `host:port` list |
| `MONGO_REPLICA_SET` | rs0 | Name of the replica set |
| `MONGO_DIRECT` | | `true` to only connect to the host in `MONGO_REPLICA_URIS`, see [below](#running-outside-of-the-dev-container). Needs exactly one host. |
| `MONGO_DB` | transcription | Name of the database |
| `MONGO_USERNAME`, `MONGO_PASSWORD` | See `db.env` | [Account](#the-account-of-the-server) for MongoDB |
| `FIRST_ADMIN_USERNAME`, `FIRST_ADMIN_PASSWORD` | admin, password | [Made when the server starts](#making-the-first-admin) if there are no admins |
| `MONGO_PING_TIMEOUT_SECONDS` | 10 | How long to wait for MongoDB when starting |
| `SERVER_PASSWORD_COST` | 10 | bcrypt cost of passwords and API keys, 4 to 31. Each step takes twice as long. |
| `USERNAME_MIN_LEN`, `USERNAME_MAX_LEN` | 3, 32 | Length of usernames |
| `FIRSTNAME_MIN_LEN`, `FIRSTNAME_MAX_LEN` | 1, 32 | Length of first names |
| `LASTNAME_MIN_LEN`, `LASTNAME_MAX_LEN` | 1, 32 | Length of last names |
| `ALIAS_MIN_LEN`, `ALIAS_MAX_LEN` | 1, 32 | Length of aliases |
| `PASSWORD_MIN_LEN`, `PASSWORD_MAX_LEN` | 8, 32 | Length of passwords. bcrypt can't do more than 72. |
| `ROOM_NAME_MIN_LEN`, `ROOM_NAME_MAX_LEN` | 1, 32 | Length of room names |
| `MICROPHONE_SERVER_NAME_MIN_LEN`, `MICROPHONE_SERVER_NAME_MAX_LEN` | 1, 32 | Length of the names of microphone servers |
| `CHAT_MESSAGE_MAX_LEN` | 4000 | Longest message in a chat, in characters. At most 100,000. |
| `LLM_CONTEXT_MAX_LEN` | 2000 | Longest [LLM context](#llm-context) of a user, in characters. At most 100,000. |
| `TREE_NAME_MAX_LEN` | 64 | Longest name of a [question tree](#question-trees), in characters. At most 1000. |
| `TREE_DESCRIPTION_MAX_LEN` | 500 | Longest description of a question tree, in characters. At most 1000. |
| `TREE_QUESTION_MAX_LEN` | 200 | Longest question or option in a tree, in characters. At most 1000. |
| `USER_CODE_MIN`, `USER_CODE_MAX` | 1, 9999 | Range of user codes |
| `USER_SEARCH_MAX_RESULTS` | 50 | Max number of users a search returns |
| `USER_SEARCH_MAX_LEN` | 100 | Longest search that is allowed, in characters |
| `MAX_SESSIONS` | 5 | Max number of sessions per user |
| `MAX_PASSWORD_ATTEMPTS` | 5 | Wrong passwords in a row before a user is locked out |
| `SESSION_TOKEN_LEN` | 32 | Length of session tokens, at least 21 so they can't be guessed |
| `SESSION_LENGTH_SECONDS` | 604800 | How long a session lasts, 7 days |
| `MAX_API_KEYS` | 5 | Max number of [API keys](#api-keys) per user, at most 100. Paused and expired ones count too. |
| `API_KEY_LEN` | 32 | Length of the secret part of API keys, at least 22 so they can't be guessed. bcrypt can't do more than 72. |
| `API_KEY_NAME_MIN_LEN`, `API_KEY_NAME_MAX_LEN` | 1, 64 | Length of the names of API keys, at most 1000 |
| `API_KEY_DESCRIPTION_MAX_LEN` | 500 | Longest description of an API key, in characters. At most 1000. |
| `WATCH_SESSIONS_POLLING_PERIOD_S` | 1 | How often `WatchSessions` removes expired sessions |
| `MAX_OPEN_STREAMS` | 500 | Max number of open streams, from all users together. At most 10,000, and MongoDB has to allow 100 more connections than this. |

### Running outside of the dev container
MongoDB is forwarded to port 8050, but the replica set tells clients to connect to `mongodb:27017`, which only exists inside of Docker. `MONGO_DIRECT` ignores that and stays on the host you give it:
```
set -a; . local-dev/env/common.env; . local-dev/env/server/server.env; . local-dev/env/server/db.env; set +a
export MONGO_REPLICA_URIS=127.0.0.1:8050 MONGO_DIRECT=true SERVER_GRPC_IP=127.0.0.1 SERVER_GRPC_PORT=8081 SERVER_HTTP_IP=127.0.0.1 SERVER_HTTP_PORT=8084 AI_URL=http://127.0.0.1:8083
go run .
```
`make run` does the same.

Stop the dev container first, because it uses ports 8081 and 8084 too. Don't use this in production: if another member of the replica set becomes the primary, the server won't follow it.

## Building
```
make build
```
This makes one file that doesn't need anything else: `dist/transcription-server`. It only needs Docker, and works on any Linux. For another kind of processor than the one of this computer, use `make build ARCH=arm64` or `ARCH=amd64`. `make help` shows what else there is. The version of the server is the git tag or commit.

It gets its settings from environment variables, like in development. See [Deploying](#deploying) before using it.

## Deploying
The server doesn't encrypt anything. Without TLS, anyone on the network can read passwords, session tokens, and API keys. **Don't use it outside of development until all of these are true:**
- [ ] A proxy that supports gRPC, like [Caddy](#caddy) or nginx, is in front of the server and does the TLS.
- [ ] Clients connect to the proxy with `https://`. The app only uses TLS if the host starts with that.
- [ ] The server can't be reached without the proxy. If they are on the same computer, set `SERVER_GRPC_IP` and `SERVER_HTTP_IP` to `127.0.0.1`. Otherwise, the network between them has to be private and trusted.
- [ ] The proxy doesn't close quiet streams. They can go hours without sending anything, and nginx stops them after 60 seconds by default (`grpc_read_timeout`).
- [ ] MongoDB can't be reached from outside, and doesn't use the passwords from `db.env`.
- [ ] The server uses [its own MongoDB account](#the-account-of-the-server), not root.
- [ ] `FIRST_ADMIN_USERNAME` and `FIRST_ADMIN_PASSWORD` are [removed](#making-the-first-admin) after the first start.

To check the first three, connect from another computer. `https://` has to work through the proxy, and the server's own ports have to be closed.

### Caddy
This is enough for a server on the same computer. `h2c` is needed because gRPC only works with HTTP/2:
```
transcription.example.com {
	reverse_proxy /webhook/* 127.0.0.1:8080
	reverse_proxy h2c://127.0.0.1:50051
}
```
Caddy gets the certificate by itself. Clients then connect to `https://transcription.example.com`. Webhooks use the same address, so set `WEBHOOK_URL` to that too.

## Installing it as a service
Read [Deploying](#deploying) first. If it was built somewhere else, copy the `dist` and `deploy` directories and the `Makefile` to the computer it should run on. Then run this from the directory that has them:
```
sudo make install
sudo nano /etc/transcription/transcription-server.env
```
At least set `WEBHOOK_URL`, `MONGO_PASSWORD`, and the settings for [the first admin](#making-the-first-admin). Only root can read the file. It only listens on `127.0.0.1` unless you change that. Then start it:
```
sudo systemctl start transcription-server
```
From now on it starts with the computer, and again after 5 seconds if it stops.

| To | Run |
| --- | --- |
| Check that it's running | `systemctl status transcription-server` |
| Read the log | `journalctl -u transcription-server -f` |
| Use changes to the settings | `sudo systemctl restart transcription-server` |
| Update it | `sudo make install` with the new version. It keeps your settings, and restarts the service if it's running. If there are new settings, it says which ones to add first. |
| Remove it | `sudo make uninstall`. It keeps the settings. |

It runs as a temporary user that can't change any files. If you change what the server needs, also change `deploy/transcription-server.service`.

## Tests
With the databases started:
```
make test
```
It loads the env files first, and works inside and outside of the dev container.
The repository, login, admin, search, room, recording, chat, question tree, analysis, webhook, microphone server, listening, session, and API key tests use a real MongoDB. Each one makes its own database and drops it afterwards, so they never touch your development data. They are skipped if the env files aren't loaded.

`TestMethodPrivileges` has a list of every request, who can use it, and if that works with an API key. It fails if a request is missing, so a new one can't be left open by accident.

The tests for listening use a fake microphone server, and one of them goes through the interceptors and a real connection. Use `go test -race` after changing something there.

There are no tests for the rest of logging in or most of the handlers yet.

## Adding a request
1. Add it to a proto in `local-dev/proto`, and run `apply` to regenerate the Go code.
2. Add the query to `src/repository`, the logic to `src/service`, and the handler to `src/grpc`.
3. If a problem can be about a new field, add it to `Field` in `util/problem.proto`. See [Fields](#fields).
4. If it's a new service, register it in `main.go`.
5. Decide who can use it, and if an API key can too. Add it to `wantAccess` in `src/grpc/permissions_test.go`.
6. Add a request to `local-dev/bruno`, and describe it in its docs.
7. Update the table in [Requests](#requests).

Requests need a session or API key unless you add them to `isPublic`. Every user can use them with both, unless you add them to `requirements` or their whole service is already in it, like `Auth` and `UserAdmin`. See [Permissions](#permissions).

`local-dev` is its own repo, so commit and push the changes there too.

## Known limitations
- The server can't encrypt connections by itself, see [Deploying](#deploying).
- Anyone who knows a username or user code can lock that user out by using wrong passwords. If the only admin is locked out, set their `password_attempts` to 0 in the database.
- Disabled and deleted users are told that their account hasn't been approved yet when they log in.
- The last admin can disable themselves. That can only be undone in the database.
- One user can use up all the open streams. There is no limit per user.
- The user code can't be changed after registering, except in the database.
- Transcriptions, chats, and analyses can't be deleted, except in the database.
- If the server stops while it's waiting for the last text of a recording, that text is lost.
- Someone who has the API key of an admin can't add a user or change a password with it, but they can change the privileges of a user who already exists.
- When an API key was last used is only in the logs.
- Webhooks only remember their last call, and there is no limit on how often they can be called.
- Admins can read every chat, and users aren't told when they do.
- A chat always sends everything to the LLM. If the transcription is too long for the model, there can't be a chat about it.
