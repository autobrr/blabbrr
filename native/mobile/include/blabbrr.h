#ifndef BLABBRR_H
#define BLABBRR_H

#include <stdbool.h>
#include <stddef.h>
#include <stdint.h>

typedef struct BlabbrrClient BlabbrrClient;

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
char *blabbrr_ask(const BlabbrrClient *client, const uint8_t *json, size_t length);
char *blabbrr_catalog(void);
void blabbrr_release(char *text);
void blabbrr_stop(BlabbrrClient *client);

#endif
