#pragma once

#include <stdbool.h>
#include <stddef.h>
#include <stdint.h>

typedef struct BlabbrrClient BlabbrrClient;

/*
 * The callbacks of one client. `context` and every callback must stay valid until
 * `blabbrr_stop` returns, and no callback runs after that.
 *
 * Every pointer passed to a callback is borrowed for that call only: copy what you keep.
 * `json` and `bytes` are not NUL-terminated, so read `length` bytes. `api` and `cookie` are
 * NUL-terminated.
 *
 * `update` and `event` run one at a time, in order, on the client's own thread. The other
 * callbacks may run on any thread, that one included. `blabbrr_ask` called on the client's
 * own thread, which means from inside a callback, answers `null`: ask after the callback
 * returns.
 *
 * `picture` runs once for each `picture` command with an `id` until the client stops, also
 * after the connection changes, with NULL `bytes` when there is no picture. Give each request
 * its own `id`.
 *
 * `load_session` returns NULL or a NUL-terminated string allocated with `malloc`. The
 * client takes ownership and releases it with `free`. `save_session` stores `cookie` for
 * `api`, or removes it when `cookie` is NULL, and returns whether that worked.
 */
typedef struct {
  void *context;
  void (*update)(void *context, const uint8_t *json, size_t length);
  void (*event)(void *context, const uint8_t *json, size_t length);
  void (*picture)(void *context, uint64_t id, const uint8_t *bytes, size_t length);
  char *(*load_session)(void *context, const char *api);
  bool (*save_session)(void *context, const char *api, const char *cookie);
} BlabbrrHost;

BlabbrrClient *blabbrr_start(BlabbrrHost host, const char *data_dir);
void blabbrr_send(const BlabbrrClient *client, const uint8_t *json, size_t length);
/* Returns NULL when `json` is NULL or not UTF-8. Release the answer with `blabbrr_release`. */
char *blabbrr_ask(const BlabbrrClient *client, const uint8_t *json, size_t length);
/* Release the result with `blabbrr_release`. */
char *blabbrr_catalog(void);
void blabbrr_release(char *text);
/* Waits for running callbacks to return, so never call it from inside a callback. */
void blabbrr_stop(BlabbrrClient *client);
