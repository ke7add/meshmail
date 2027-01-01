#!/usr/bin/env python3
# Makes modem73's OFDM decoder read each symbol as soon as it has arrived.
# Used by Meshmail's modem/build.sh. Usage: early_apply.py MODEM73_DIR
#
# The decoder finds the start of a frame in a buffer of five symbols, and by
# then the first data symbol is in it. But it read every symbol at the OLD end
# of that buffer, four symbols after it had come in: a frame was handed over
# 0.55 s after its end. Now it reads each where it lies, 16 ms after its last
# sample. That margin is what the second tries at a frame that did not decode
# look at beyond its end, so they see all that they saw before. The samples,
# and so the result, are the same.
import sys
p = sys.argv[1] + '/modem.hh'
s = open(p).read()
def sub(old, new):
    global s
    if s.count(old) != 1:
        sys.exit("early decode: expected 1 of %r, found %d" % (old[:60], s.count(old)))
    s = s.replace(old, new)
sub("    int samples_needed_ = 0;\n", "    int samples_needed_ = 0;\n    // Meshmail: where in frame_raw_ the next symbol starts, and how much must be there after it\n    int next_start_ = 0;\n    static const int early_margin = rate / 64;\n")
sub("                    samples_needed_ = symbol_pos + symbol_len + 2 * extended_len;\n",
    "                    next_start_ = symbol_pos + symbol_len + 2 * extended_len;\n"
    "                    samples_needed_ = std::max(1, next_start_ + extended_len + early_margin - buffer_len);\n")
sub("                frame_sym_start_[symbol_index_] = (int)frame_raw_.size() - buffer_len;\n",
    "                frame_sym_start_[symbol_index_] = next_start_;\n"
    "                buf_ = frame_raw_.data() + next_start_;\n")
sub("                    samples_needed_ = extended_len + pending_shift_;\n",
    "                    next_start_ += extended_len + pending_shift_;\n"
    "                    samples_needed_ = std::max(1, next_start_ + extended_len + early_margin - (int)frame_raw_.size());\n")
open(p, 'w').write(s)
print("early decoding added to", sys.argv[1])
