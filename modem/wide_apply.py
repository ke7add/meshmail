#!/usr/bin/env python3
# Adds the wide (about 6 kHz) OFDM layout to a modem73 2.5.0 source tree, beside
# the standard modem, which is not touched. Used by Meshmail's modem/build.sh.
# Usage: apply.py MODEM73_DIR   (wide/ with wide_modem.hh must already be in it)
import sys
d = sys.argv[1]
def sub(path, old, new, cnt=1):
    p = d + '/' + path
    s = open(p).read()
    if s.count(old) != cnt:
        sys.exit("%s: expected %d of %r, found %d" % (path, cnt, old[:60], s.count(old)))
    open(p, 'w').write(s.replace(old, new))

# a packet and its encode key say whether the wide layout is wanted
sub('kiss_tnc.hh', "    bool beacon = false;\n    bool manual = false;\n    TxPacket() :", "    bool beacon = false;\n    bool manual = false;\n    bool wide = false;  // Meshmail: send in the wide layout\n    TxPacket() :")
NEW = 'struct TxEncodeKey' in open(d + '/kiss_tnc.hh').read()  # the Linux source prepares frames ahead; the Windows fork encodes as it sends
if NEW:
    sub('kiss_tnc.hh', "    int64_t call_sign = 0;\n    bool postamble = false;\n\n    bool operator==(const TxEncodeKey& other) const {\n        return modem_type == other.modem_type &&", "    int64_t call_sign = 0;\n    bool postamble = false;\n    bool wide = false;\n\n    bool operator==(const TxEncodeKey& other) const {\n        return wide == other.wide && modem_type == other.modem_type &&")

f = 'kiss_tnc_impl.hh'
sub(f, '#include "modem.hh"\n', '#include "modem.hh"\n#include "wide/wide_modem.hh"  // Meshmail: the wide layout, beside the standard one\n')
sub(f, "    std::unique_ptr<Encoder48k> encoder_;\n    std::unique_ptr<Decoder48k> decoder_;\n", "    std::unique_ptr<Encoder48k> encoder_;\n    std::unique_ptr<Decoder48k> decoder_;\n    std::unique_ptr<EncoderWide48k> encoder_w_;  // only with MESHMAIL_WIDE set\n    std::unique_ptr<DecoderWide48k> decoder_w_;\n")
sub(f, "        decoder_->configure_frontend(config.center_freq, config.rx_filter_enabled);\n", "        decoder_->configure_frontend(config.center_freq, config.rx_filter_enabled);\n        if (std::getenv(\"MESHMAIL_WIDE\")) {\n            std::cerr << \"  Creating wide OFDM encoder/decoder\" << std::endl;\n            encoder_w_ = std::make_unique<EncoderWide48k>();\n            decoder_w_ = std::make_unique<DecoderWide48k>();\n            decoder_w_->configure_frontend(OFDM_WIDE_CENTER_HZ, config.rx_filter_enabled);\n        }\n")
if NEW:
    # key and capacity
    sub(f, "        key.center_freq = modem_config_.center_freq;\n        key.call_sign = modem_config_.call_sign;\n        key.postamble = config_.postamble;\n        return key;\n", "        key.center_freq = modem_config_.center_freq;\n        key.call_sign = modem_config_.call_sign;\n        key.postamble = config_.postamble;\n        key.wide = packet.wide && encoder_w_ && key.modem_type == 0;\n        return key;\n")
    sub(f, "        prepared.capacity = mode_capacity(prepared.key.modem_type, packet.oper_mode);\n", "        prepared.capacity = mode_capacity(prepared.key.modem_type, packet.oper_mode);\n        if (prepared.key.wide)\n            prepared.capacity = EncoderWide48k::get_payload_size(prepared.key.mode & 0xff);\n")
    sub(f, "        } else {\n            prepared.samples = encoder_->encode(\n                framed_data.data(), framed_data.size(),\n                prepared.key.center_freq,\n                prepared.key.call_sign,\n                prepared.key.mode,\n                prepared.key.postamble\n            );", "        } else if (prepared.key.wide) {\n            prepared.samples = encoder_w_->encode(\n                framed_data.data(), framed_data.size(),\n                OFDM_WIDE_CENTER_HZ,\n                prepared.key.call_sign,\n                prepared.key.mode & 0xff\n            );\n        } else {\n            prepared.samples = encoder_->encode(\n                framed_data.data(), framed_data.size(),\n                prepared.key.center_freq,\n                prepared.key.call_sign,\n                prepared.key.mode,\n                prepared.key.postamble\n            );")
else:
    sub(f, "                    bool sent = transmit(cur.data, cur.oper_mode, first, !have_next,", "                    tx_wide_now_ = cur.wide && encoder_w_;\n                    bool sent = transmit(cur.data, cur.oper_mode, first, !have_next,")
    sub(f, "            size_t cap = mode_capacity(config_.modem_type, oper_mode_override);\n", "            size_t cap = mode_capacity(config_.modem_type, oper_mode_override);\n            if (tx_wide_now_ && config_.modem_type == 0)\n                cap = EncoderWide48k::get_payload_size(tx_mode & 0xff);\n")
    sub(f, "        } else {\n            samples = encoder_->encode(\n                framed_data.data(), framed_data.size(),\n                modem_config_.center_freq,\n                modem_config_.call_sign,\n                tx_mode,\n                config_.postamble\n            );", "        } else if (tx_wide_now_) {\n            samples = encoder_w_->encode(\n                framed_data.data(), framed_data.size(),\n                OFDM_WIDE_CENTER_HZ,\n                modem_config_.call_sign,\n                tx_mode & 0xff\n            );\n        } else {\n            samples = encoder_->encode(\n                framed_data.data(), framed_data.size(),\n                modem_config_.center_freq,\n                modem_config_.call_sign,\n                tx_mode,\n                config_.postamble\n            );")
    sub(f, "    std::unique_ptr<DecoderWide48k> decoder_w_;\n", "    std::unique_ptr<DecoderWide48k> decoder_w_;\n    bool tx_wide_now_ = false;  // set by the sending thread for the frame in hand\n")
# queueing: bit 0x1000 of the mode asks for wide
sub(f, "    void queue_data_ex(const std::vector<uint8_t>& data, int oper_mode) {\n        size_t effective_payload = mode_capacity(config_.modem_type, oper_mode) - 2;\n", "    void queue_data_ex(const std::vector<uint8_t>& data, int oper_mode) {\n        // Meshmail: 0x1000 added to the mode asks for the wide layout. Such a\n        // frame is never split.\n        if (oper_mode >= 0 && (oper_mode & 0x1000)) {\n            oper_mode &= 0xfff;\n            TxPacket p(data, oper_mode);\n            p.wide = (bool)encoder_w_;\n            tx_queue_.push(std::move(p));\n            return;\n        }\n        size_t effective_payload = mode_capacity(config_.modem_type, oper_mode) - 2;\n")
# receive: the same audio goes to the wide decoder too
sub(f, "                    if (ofdm_rx)\n                        decoder_->process(buffer.data(), n, frame_callback);\n", "                    if (ofdm_rx)\n                        decoder_->process(buffer.data(), n, frame_callback);\n                    if (ofdm_rx && decoder_w_)\n                        decoder_w_->process(buffer.data(), n, wide_frame_callback);\n")
sub(f, "        auto robust_frame_callback = [this, &deliver_to_clients, &robust_info](const uint8_t* data, size_t len) {", "        // Meshmail: a frame in the wide layout. Reported like a standard one,\n        // with \" wide\" after the mode's name.\n        auto wide_frame_callback = [this, &deliver_to_clients](const uint8_t* data, size_t len) {\n            set_tx_lockout(RX_LOCKOUT_SECONDS);\n            float snr = decoder_w_->get_last_snr();\n            float last_ber = decoder_w_->get_last_ber();\n            float ber_pct = (last_ber >= 0) ? last_ber * 100.0f : -1.0f;\n            auto payload = unframe_length(data, len);\n            if (payload.empty())\n                return;\n            RxFrameInfo info;\n            info.modem = \"ofdm\";\n            info.oper_mode = decoder_w_->oper_mode;\n            info.mode = ofdm_mode_name(info.oper_mode) + std::string(\" wide\");\n            info.modulation = ofdm_modulation_name(info.oper_mode);\n            info.code_rate = ofdm_code_rate_name(info.oper_mode);\n            info.frame_size = ofdm_frame_size_name(info.oper_mode);\n            deliver_to_clients(payload, snr, ber_pct, false, info);\n        };\n\n        auto robust_frame_callback = [this, &deliver_to_clients, &robust_info](const uint8_t* data, size_t len) {")
sub(f, "                    dcd_active_ = (ofdm_rx && decoder_->in_frame()) ||", "                    dcd_active_ = (ofdm_rx && decoder_->in_frame()) ||\n                                  (ofdm_rx && decoder_w_ && decoder_w_->in_frame()) ||")
print("wide layout added to", d)

# From 0.3.18: the last 40 seconds of receive audio are kept, and written as a
# WAV file (16-bit, one channel) when Meshmail asks by leaving an empty file
# named like the recording with ".ask" after it. MESHMAIL_REC names the
# recording. It is how a failing layout is examined on a real radio.
sub(f, "    std::unique_ptr<DecoderWide48k> decoder_w_;\n", """    std::unique_ptr<DecoderWide48k> decoder_w_;
    std::vector<float> mm_ring_;
    size_t mm_at_ = 0, mm_since_ = 0;
    bool mm_full_ = false;
    void mm_keep(const float* p, int n) {
        static const char* path = getenv("MESHMAIL_REC");
        if (!path || !*path || n <= 0) return;
        if (mm_ring_.empty()) mm_ring_.resize((size_t)config_.sample_rate * 40);
        for (int i = 0; i < n; ++i) {
            mm_ring_[mm_at_] = p[i];
            if (++mm_at_ == mm_ring_.size()) { mm_at_ = 0; mm_full_ = true; }
        }
        if ((mm_since_ += n) < (size_t)config_.sample_rate / 4) return;
        mm_since_ = 0;
        std::string ask = std::string(path) + ".ask", part = std::string(path) + ".part";
        FILE* a = fopen(ask.c_str(), "rb");
        if (!a) return;
        fclose(a);
        remove(ask.c_str());
        FILE* o = fopen(part.c_str(), "wb");
        if (!o) return;
        size_t count = mm_full_ ? mm_ring_.size() : mm_at_, start = mm_full_ ? mm_at_ : 0;
        uint32_t rate = (uint32_t)config_.sample_rate, bytes = (uint32_t)count * 2, u32;
        uint16_t u16;
        fwrite("RIFF", 1, 4, o); u32 = 36 + bytes; fwrite(&u32, 4, 1, o);
        fwrite("WAVEfmt ", 1, 8, o); u32 = 16; fwrite(&u32, 4, 1, o);
        u16 = 1; fwrite(&u16, 2, 1, o); fwrite(&u16, 2, 1, o);
        fwrite(&rate, 4, 1, o); u32 = rate * 2; fwrite(&u32, 4, 1, o);
        u16 = 2; fwrite(&u16, 2, 1, o); u16 = 16; fwrite(&u16, 2, 1, o);
        fwrite("data", 1, 4, o); fwrite(&bytes, 4, 1, o);
        for (size_t k = 0; k < count; ++k) {
            float v = mm_ring_[(start + k) % mm_ring_.size()] * 32767.0f;
            int16_t s = (int16_t)(v > 32767.0f ? 32767.0f : v < -32768.0f ? -32768.0f : v);
            fwrite(&s, 2, 1, o);
        }
        fclose(o);
        remove(path);
        rename(part.c_str(), path);
    }
""")
sub(f, "                    if (ofdm_rx)\n                        decoder_->process(buffer.data(), n, frame_callback);\n", "                    mm_keep(buffer.data(), n);\n                    if (ofdm_rx)\n                        decoder_->process(buffer.data(), n, frame_callback);\n")

# From 0.3.22: several frames in one transmission. 0x2000 added to a frame's
# mode says the next frame follows at once: the modem waits a moment for it to
# be queued, sends it without unkeying (0.2 s apart), and only after a frame
# without the mark sends the tail and lets go. modem73 has this for its own
# carrier-sense mode ("burst"), up to four frames and not with VOX; here it is
# asked for frame by frame, and with VOX a tone fills the gap so the radio
# stays keyed.
sub('kiss_tnc.hh', "    bool wide = false;  // Meshmail: send in the wide layout\n", "    bool wide = false;  // Meshmail: send in the wide layout\n    bool mm_more = false;  // Meshmail: the next frame follows in the same transmission\n")
sub(f, "    void queue_data_ex(const std::vector<uint8_t>& data, int oper_mode) {\n", "    void queue_data_ex(const std::vector<uint8_t>& data, int oper_mode) {\n        bool mm_more = oper_mode >= 0 && (oper_mode & 0x2000);\n        if (mm_more) oper_mode &= ~0x2000;\n")
sub(f, "            p.wide = (bool)encoder_w_;\n            tx_queue_.push(std::move(p));\n", "            p.wide = (bool)encoder_w_;\n            p.mm_more = mm_more;\n            tx_queue_.push(std::move(p));\n")
sub(f, "            tx_queue_.push(TxPacket(data, oper_mode >= 0 ? oper_mode : auto_mode_for(data.size())));\n", "            TxPacket p(data, oper_mode >= 0 ? oper_mode : auto_mode_for(data.size()));\n            p.mm_more = mm_more;\n            tx_queue_.push(std::move(p));\n")
sub(f, "                    bool have_next = remaining > 0 && tx_queue_.pop(next);\n", "                    if (cur.mm_more) {\n                        // Meshmail: the frame that follows this one is on its way.\n                        for (int w = 0; w < 100 && tx_queue_.empty() && g_running; ++w)\n                            std::this_thread::sleep_for(std::chrono::milliseconds(5));\n                        if (remaining < 1) remaining = 1;\n                    }\n                    bool have_next = remaining > 0 && tx_queue_.pop(next);\n")
sub(f, "            int lead_samples = config_.vox_lead_ms * config_.sample_rate / 1000;\n            int tail_ms = beacon ? 0 : config_.vox_tail_ms;\n", "            int lead_samples = (first ? config_.vox_lead_ms : BURST_GAP_MS) * config_.sample_rate / 1000;\n            int tail_ms = (beacon || !last) ? 0 : config_.vox_tail_ms;\n")
s = open(d + "/" + f).read()
i = s.index("            // Tail tone\n")
j = s.index("            audio_->drain_playback();\n", i)
k = s.index("            if (g_ui_state) g_ui_state->ptt_on = false;\n", j)
s = s[:j] + "            if (last) audio_->drain_playback();\n" + s[j + len("            audio_->drain_playback();\n"):k] + "            if (g_ui_state && last) g_ui_state->ptt_on = false;\n" + s[k + len("            if (g_ui_state) g_ui_state->ptt_on = false;\n"):]
open(d + "/" + f, "w").write(s)

# The modem says when its decoder is inside a frame, which it knows a little
# sooner and more surely than Meshmail can tell from the count of syncs.
# (Only the OFDM decoders: the others often think they hear a carrier in an
# open squelch's noise.)
sub(f, "    int64_t mm_quiet_ms() const {", "    bool mm_in_frame_ = false;\n    bool mm_rx() const { return mm_in_frame_; }\n    int64_t mm_quiet_ms() const {")
sub(f, "                    if (dcd_active_) {\n                        if (tnow - last_dcd_ms_ > 1500 &&", "                    mm_in_frame_ = (ofdm_rx && decoder_->in_frame()) || (ofdm_rx && decoder_w_ && decoder_w_->in_frame());\n                    if (dcd_active_) {\n                        if (tnow - last_dcd_ms_ > 1500 &&")
sub('kiss_tnc.cc', 'cJSON_AddNumberToObject(j, "mm_quiet_ms", (double)tnc.mm_quiet_ms());', 'cJSON_AddNumberToObject(j, "mm_quiet_ms", (double)tnc.mm_quiet_ms());\n                cJSON_AddBoolToObject(j, "mm_rx", tnc.mm_rx());')
print("frames in one transmission added to", d)

# How loud the receiver's hiss is above the signal's own frequencies. An FM
# receiver with its squelch open hisses on an empty channel, and the hiss goes
# as soon as a carrier comes, before any sound is sent on it. The level of the
# whole audio does not show that: a signal can be as loud as the hiss. Up here
# there is no signal, only hiss. radio/hiss.go decides what it means.
sub(f, "    int64_t mm_quiet_ms() const {", """    struct MmBiquad {
        double b0, b1, b2, a1, a2, x1 = 0, x2 = 0, y1 = 0, y2 = 0;
        MmBiquad(bool high, double hz, double q, double rate) {
            double w = 2 * 3.14159265358979 * hz / rate, c = std::cos(w), al = std::sin(w) / (2 * q), a0 = 1 + al;
            b1 = (high ? -(1 + c) : 1 - c) / a0;
            b0 = b2 = std::fabs(b1) / 2;
            a1 = -2 * c / a0;
            a2 = (1 - al) / a0;
        }
        double operator()(double x) {
            double y = b0 * x + b1 * x1 + b2 * x2 - a1 * y1 - a2 * y2;
            x2 = x1; x1 = x; y2 = y1; y1 = y;
            return y;
        }
    };
    std::vector<MmBiquad> mm_hiss_f_;
    double mm_hiss_sum_ = 0, mm_hiss_last_[3] = {0, 0, 0};
    int mm_hiss_n_ = 0;
    std::atomic<float> mm_hiss_db_{0.0f};  // 0: nothing measured yet
    float mm_hiss_db() const { return mm_hiss_db_.load(); }
    void mm_hiss(const float *b, int n) {
        const double rate = config_.sample_rate;
        if (mm_hiss_f_.empty()) {
            // The signal ends 1200 Hz above its centre and is far stronger, so the edge is steep.
            double lo = std::max(5000, config_.center_freq + 2600), hi = lo + 2500;
            if (hi > rate * 0.45) return;
            for (double q : {0.5043, 0.5412, 0.6302, 0.8213, 1.3066, 3.8306})
                mm_hiss_f_.emplace_back(true, lo, q, rate);
            for (double q : {0.5412, 1.3066})
                mm_hiss_f_.emplace_back(false, hi, q, rate);
        }
        for (int i = 0; i < n; i++) {
            double x = b[i] + 1e-12;
            for (auto &g : mm_hiss_f_) x = g(x);
            mm_hiss_sum_ += x * x;
            if (++mm_hiss_n_ < rate / 50) continue;
            mm_hiss_last_[2] = mm_hiss_last_[1];
            mm_hiss_last_[1] = mm_hiss_last_[0];
            mm_hiss_last_[0] = mm_hiss_sum_ / mm_hiss_n_;
            mm_hiss_sum_ = mm_hiss_n_ = 0;
            double p = (mm_hiss_last_[0] + mm_hiss_last_[1] + mm_hiss_last_[2]) / 3;
            mm_hiss_db_.store((float)std::max(-100.0, 10 * std::log10(p + 1e-12)));
        }
    }
    int64_t mm_quiet_ms() const {""")
sub(f, "                    mm_keep(buffer.data(), n);\n", "                    mm_keep(buffer.data(), n);\n                    mm_hiss(buffer.data(), n);\n")
sub('kiss_tnc.cc', 'cJSON_AddBoolToObject(j, "mm_rx", tnc.mm_rx());', 'cJSON_AddBoolToObject(j, "mm_rx", tnc.mm_rx());\n                cJSON_AddNumberToObject(j, "mm_hiss_db", tnc.mm_hiss_db());')
print("the hiss meter added to", d)

# The callsign in Morse, for stations whose owner has switched it on. 0x4000 in
# place of a frame's mode says the data is not a frame but Morse to sound, as
# dots, dashes and spaces. radio/morse.go writes it and core/ident.go says when.
# It goes through the same keying as a frame: the key-up delay, the VOX tones
# and the time limit on the transmitter are the modem's own. The speed is fixed
# here at 19.2 words a minute (62.5 ms a dot), as FCC rule 97.119 allows an
# automatic Morse identification no more than 20.
sub('kiss_tnc.hh', "    bool mm_more = false;  // Meshmail: the next frame", "    bool mm_cw = false;  // Meshmail: the data is Morse to sound, not a frame\n    bool mm_more = false;  // Meshmail: the next frame")
sub(f, "        bool mm_more = oper_mode >= 0 && (oper_mode & 0x2000);\n", "        if (oper_mode == 0x4000) {\n            TxPacket p(data, 0);\n            p.mm_cw = true;\n            tx_queue_.push(std::move(p));\n            return;\n        }\n        bool mm_more = oper_mode >= 0 && (oper_mode & 0x2000);\n")
if NEW:
    sub(f, "        prepared.capacity = mode_capacity(prepared.key.modem_type, packet.oper_mode);\n", "        if (packet.mm_cw) {\n            prepared.samples = mm_morse(packet.data);\n            return prepared;\n        }\n        prepared.capacity = mode_capacity(prepared.key.modem_type, packet.oper_mode);\n")
else:
    sub(f, "                    tx_wide_now_ = cur.wide && encoder_w_;\n", "                    tx_wide_now_ = cur.wide && encoder_w_;\n                    tx_cw_now_ = cur.mm_cw;\n")
    sub(f, "    bool tx_wide_now_ = false;", "    bool tx_cw_now_ = false;\n    bool tx_wide_now_ = false;")
    sub(f, "        } else if (tx_wide_now_) {\n", "        } else if (tx_cw_now_) {\n            samples = mm_morse(data);\n        } else if (tx_wide_now_) {\n")
sub(f, "    // Generate a sine wave tone for VOX triggering\n", """    // Meshmail: Morse at 750 Hz. Between the dots and dashes there is silence,
    // but with VOX keying a quieter 1200 Hz tone (that of the VOX lead), 3 dB
    // weaker than a data frame, which keeps the interface keyed.
    std::vector<float> mm_morse(const std::vector<uint8_t>& text) {
        const int unit = config_.sample_rate / 16;
        std::vector<bool> on(3, false);  // one entry a dot's length
        bool any = false;
        for (uint8_t c : text) {
            if (on.size() > 320) return {};  // 20 seconds: no callsign is that long
            if (c == '.' || c == '-') {
                on.insert(on.end(), c == '-' ? 3 : 1, true);
                on.push_back(false);
                any = true;
            } else {
                on.insert(on.end(), 2, false);
            }
        }
        if (!any) return {};
        on.insert(on.end(), 2, false);
        const float fill = config_.ptt_type == PTTType::VOX ? MM_CW_FILL : 0.0f;
        const double w = 2 * 3.14159265358979 / config_.sample_rate;
        const float step = 1.0f / (config_.sample_rate / 200);  // 5 ms to rise or fall, so that it does not click
        std::vector<float> out(on.size() * unit);
        float key = 0, edge = 0;
        for (size_t i = 0; i < out.size(); ++i) {
            key = std::min(1.0f, std::max(0.0f, key + (on[i / unit] ? step : -step)));
            edge = std::min(1.0f, edge + step);
            float k = key * key * (3 - 2 * key);
            out[i] = k * MM_CW_LEVEL * (float)std::sin(w * 750 * i) + (1 - k) * edge * fill * (float)std::sin(w * 1200 * i);
        }
        return out;
    }
    static constexpr float MM_CW_LEVEL = 0.6f, MM_CW_FILL = 0.35f;

    // Generate a sine wave tone for VOX triggering
""")
print("Morse identification added to", d)
