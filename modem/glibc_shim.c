/* Keeps the binary loadable on older glibc (2.35+): supplies the few
   newer symbols locally instead of importing them. No libc headers that
   redirect to the C23 names are included here on purpose. */
typedef __builtin_va_list va_list_;
#if defined(__x86_64__)
#define OLDVER "GLIBC_2.2.5"
#elif defined(__aarch64__)
#define OLDVER "GLIBC_2.17"
#endif
extern long __strtol_internal(const char *, char **, int, int);
extern long long __strtoll_internal(const char *, char **, int, int);
extern unsigned long __strtoul_internal(const char *, char **, int, int);
extern int old_vsscanf(const char *, const char *, va_list_);
__asm__(".symver old_vsscanf,vsscanf@" OLDVER);
extern float old_fmodf(float, float);
__asm__(".symver old_fmodf,fmodf@" OLDVER);
extern long getrandom(void *, unsigned long, unsigned);

long __isoc23_strtol(const char *a, char **b, int c) { return __strtol_internal(a, b, c, 0); }
long long __isoc23_strtoll(const char *a, char **b, int c) { return __strtoll_internal(a, b, c, 0); }
unsigned long __isoc23_strtoul(const char *a, char **b, int c) { return __strtoul_internal(a, b, c, 0); }
int __isoc23_sscanf(const char *s, const char *f, ...) {
  va_list_ ap; __builtin_va_start(ap, f);
  int r = old_vsscanf(s, f, ap);
  __builtin_va_end(ap); return r;
}
float fmodf(float x, float y) { return old_fmodf(x, y); }
unsigned int arc4random(void) {
  unsigned int v = 0; unsigned long got = 0;
  while (got < sizeof v) { long n = getrandom((char *)&v + got, sizeof v - got, 0); if (n > 0) got += n; }
  return v;
}
