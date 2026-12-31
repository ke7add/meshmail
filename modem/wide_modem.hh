// The wide (about 6 kHz) OFDM layout, beside modem73's own modem code and
// without touching it. It is modem73's own modem compiled a second time, in
// namespace wide73, with one number changed: the symbol is 2.5 times shorter
// (rate*4/75 samples, 53.3 ms), which puts the same 320 tones 18.75 Hz apart
// over 6 kHz. So it has everything the standard modem has, sample-clock
// tracking included. (0.3.16 and 0.3.17 carried modem73fm's wide layout, which
// is built on an older modem73 without clock tracking and failed between two
// sound cards about 100 ppm apart.)
#pragma once
#include "../modem.hh"
namespace wide73 {
#include "w_common.hh"
#include "w_schmidl_cox.hh"
#include "w_modem.hh"
}
using EncoderWide48k = wide73::Encoder48k;
using DecoderWide48k = wide73::Decoder48k;
static const int OFDM_WIDE_CENTER_HZ = 3300;
