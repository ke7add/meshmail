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
