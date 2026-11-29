# Speex DSP, echo canceller only

These files come unchanged from SpeexDSP 1.2.1, https://github.com/xiph/speexdsp
(archive SHA-256 d17ca363654556a4ff1d02cc13d9eb1fc5a8642c90b40bd54ce266c3807b91a7).
Only what the echo canceller and its residual-echo filter need was copied:
mdf.c, preprocess.c, fftwrap.c, smallft.c, filterbank.c and their headers.

`include/speex/speexdsp_config_types.h` is the one file written here; the Speex build system
would normally generate it.

License: see COPYING (BSD style).
