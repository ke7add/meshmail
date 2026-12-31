// The wide (about 6 kHz) OFDM layout from modem73fm, carried beside modem73's own
// modem code without touching it. Everything from modem73fm lives in namespace
// wide73; the aicodix libraries and the standard headers are shared.
#pragma once
#include <iomanip>
#include <iostream>
#include <cstdint>
#include <cassert>
#include "../modem.hh"
#include "sma.hh"
#include "trigger.hh"
#include "../phy/polar_tables_rate14.hh"
#include "../phy/polar_tables_micro.hh"
#pragma push_macro("CHAN_INTERP_ALPHA")
#pragma push_macro("CHAN_ALPHA_ADAPT")
#pragma push_macro("CHAN_ALPHA_KNEE")
#pragma push_macro("CHAN_ALPHA_FLOOR")
#pragma push_macro("IMPULSE_BLANKER")
#pragma push_macro("RETRY_TWOSIDED")
#pragma push_macro("CHAN_PILOT_HIST")
#pragma push_macro("PER_TONE_PRECISION")
#pragma push_macro("OFDM_LLR_GAIN")
#pragma push_macro("OFDM_TIMING_TRACK")
#pragma push_macro("PILOT_QUALITY_GATE")
#pragma push_macro("LATE_JOIN_ALPHA")
#pragma push_macro("SC_THRESH_ON")
#pragma push_macro("SC_THRESH_OFF")
#pragma push_macro("SC_PEAK_RATIO")
#undef CHAN_INTERP_ALPHA
#undef CHAN_ALPHA_ADAPT
#undef CHAN_ALPHA_KNEE
#undef CHAN_ALPHA_FLOOR
#undef IMPULSE_BLANKER
#undef RETRY_TWOSIDED
#undef CHAN_PILOT_HIST
#undef PER_TONE_PRECISION
#undef OFDM_LLR_GAIN
#undef OFDM_TIMING_TRACK
#undef PILOT_QUALITY_GATE
#undef LATE_JOIN_ALPHA
#undef SC_THRESH_ON
#undef SC_THRESH_OFF
#undef SC_PEAK_RATIO
namespace wide73 {
#include "w_common.hh"
#include "w_schmidl_cox.hh"
#include "w_modem.hh"
}
#pragma pop_macro("CHAN_INTERP_ALPHA")
#pragma pop_macro("CHAN_ALPHA_ADAPT")
#pragma pop_macro("CHAN_ALPHA_KNEE")
#pragma pop_macro("CHAN_ALPHA_FLOOR")
#pragma pop_macro("IMPULSE_BLANKER")
#pragma pop_macro("RETRY_TWOSIDED")
#pragma pop_macro("CHAN_PILOT_HIST")
#pragma pop_macro("PER_TONE_PRECISION")
#pragma pop_macro("OFDM_LLR_GAIN")
#pragma pop_macro("OFDM_TIMING_TRACK")
#pragma pop_macro("PILOT_QUALITY_GATE")
#pragma pop_macro("LATE_JOIN_ALPHA")
#pragma pop_macro("SC_THRESH_ON")
#pragma pop_macro("SC_THRESH_OFF")
#pragma pop_macro("SC_PEAK_RATIO")
using EncoderWide48k = wide73::ModemEncoder<float, DSP::Complex<float>, 48000, wide73::OfdmWide>;
using DecoderWide48k = wide73::ModemDecoder<float, DSP::Complex<float>, 48000, wide73::OfdmWide>;
static const int OFDM_WIDE_CENTER_HZ = 3300;
