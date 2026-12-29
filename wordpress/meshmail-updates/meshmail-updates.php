<?php
/**
 * Plugin Name: Meshmail Updates
 * Description: Puts signed Meshmail versions on this site, where Meshmail stations look for updates. Find it under Tools.
 * Version: 1.0.1
 * Requires at least: 5.8
 * Requires PHP: 7.2
 * License: MIT
 *
 * Stations check the signature themselves, so nobody can release an update by
 * breaking into this site. The checks here only catch mistakes. The private
 * key is never needed on this site and must not be put here.
 */

defined( 'ABSPATH' ) || exit;

const MESHMAIL_CAP   = 'manage_options';
const MESHMAIL_MAX   = 100 * 1024 * 1024;
const MESHMAIL_PIECE = 262144;

/** The public folder: array( path, address ). */
function meshmail_folder() {
	$u = wp_upload_dir( null, false );
	return array( $u['basedir'] . '/meshmail', set_url_scheme( $u['baseurl'], 'https' ) . '/meshmail/' );
}

/** Reads and checks a signed list. Returns the list or a WP_Error. */
function meshmail_read_list( $raw ) {
	$bad = new WP_Error( 'meshmail', 'This is not a signed Meshmail version. Choose the file whose name ends in signed.zip.' );
	$e   = is_string( $raw ) && strlen( $raw ) <= 65536 ? json_decode( $raw, true ) : null;
	if ( ! is_array( $e ) || ! isset( $e['signed'] ) || ! is_string( $e['signed'] ) ) {
		return $bad;
	}
	$signed = base64_decode( $e['signed'], true );
	$good   = false;
	foreach ( isset( $e['sigs'] ) && is_array( $e['sigs'] ) ? $e['sigs'] : array() as $s ) {
		$key = base64_decode( isset( $s['key'] ) && is_string( $s['key'] ) ? $s['key'] : '', true );
		$sig = base64_decode( isset( $s['sig'] ) && is_string( $s['sig'] ) ? $s['sig'] : '', true );
		if ( is_string( $key ) && is_string( $sig ) && 32 === strlen( $key ) && 64 === strlen( $sig )
			&& sodium_crypto_sign_verify_detached( $sig, "meshmail release list v1\n" . $signed, $key ) ) {
			$good = true;
		}
	}
	if ( ! $good ) {
		return new WP_Error( 'meshmail', 'This version has not been signed yet. Run "Sign release" first, then choose the file it makes.' );
	}
	$l = json_decode( $signed, true );
	if ( ! is_array( $l ) || 'meshmail' !== ( $l['app'] ?? '' ) || ! is_string( $l['version'] ?? null ) || ! preg_match( '/^\d+\.\d+\.\d+$/D', $l['version'] )
		|| ! is_string( $l['expires'] ?? null ) || ! is_array( $l['files'] ?? null ) || ! $l['files'] ) {
		return $bad;
	}
	foreach ( $l['files'] as $f ) {
		// Only these names are ever written, so nothing the server could run gets in.
		if ( ! is_array( $f ) || ! is_string( $f['name'] ?? null ) || ! preg_match( '/^meshmail-\d+\.\d+\.\d+-[a-z0-9]+-[a-z0-9]+\.bin$/D', $f['name'] )
			|| ! is_int( $f['size'] ?? null ) || $f['size'] < 1 || $f['size'] > 67108864
			|| ! is_string( $f['sha256'] ?? null ) || ! preg_match( '/^[0-9a-f]{64}$/D', $f['sha256'] ) ) {
			return $bad;
		}
	}
	if ( strtotime( $l['expires'] ) <= time() ) {
		return new WP_Error( 'meshmail', 'The signature on this version has expired. Sign a fresh copy.' );
	}
	return $l;
}

/** What is published now, or null. */
function meshmail_published() {
	list( $dir ) = meshmail_folder();
	$raw = is_file( "$dir/release.json" ) ? file_get_contents( "$dir/release.json" ) : '';
	$e   = json_decode( $raw, true );
	$l   = is_array( $e ) && is_string( $e['signed'] ?? null ) ? json_decode( base64_decode( $e['signed'] ), true ) : null;
	return is_array( $l ) && is_string( $l['version'] ?? null ) ? $l : null;
}

/** Writes a file so that a visitor never sees half of it. */
function meshmail_write( $path, $data ) {
	$tmp = $path . '.' . wp_generate_password( 12, false ) . '.tmp';
	if ( strlen( $data ) !== @file_put_contents( $tmp, $data ) || ! @chmod( $tmp, 0644 ) || ! @rename( $tmp, $path ) ) {
		@unlink( $tmp );
		return false;
	}
	return true;
}

/** Checks a whole package, then publishes it. Returns a message or a WP_Error. */
function meshmail_publish( $zip_path ) {
	if ( ! class_exists( 'ZipArchive' ) ) {
		return new WP_Error( 'meshmail', 'This web host has no zip support in PHP. Ask the host to switch on the "zip" extension.' );
	}
	$zip = new ZipArchive();
	if ( true !== $zip->open( $zip_path ) ) {
		return new WP_Error( 'meshmail', 'This is not a signed Meshmail version. Choose the file whose name ends in signed.zip.' );
	}
	$raw = $zip->getFromName( 'release.json', 65537 );
	$l   = meshmail_read_list( $raw );
	if ( is_wp_error( $l ) ) {
		return $l;
	}
	$now = meshmail_published();
	if ( $now && version_compare( $l['version'], $now['version'], '<' ) ) {
		return new WP_Error( 'meshmail', "Version {$now['version']} is already published, and this is the older version {$l['version']}." );
	}
	list( $dir, $url ) = meshmail_folder();
	if ( ! wp_mkdir_p( $dir ) ) {
		return new WP_Error( 'meshmail', 'WordPress could not make its meshmail folder. Check that ordinary picture uploads work.' );
	}
	// Check every file before changing anything that stations can see.
	foreach ( array( false, true ) as $write ) {
		foreach ( $l['files'] as $f ) {
			$data = $zip->getFromName( $f['name'], $f['size'] + 1 );
			if ( ! is_string( $data ) || strlen( $data ) !== $f['size'] || hash( 'sha256', $data ) !== $f['sha256'] ) {
				return new WP_Error( 'meshmail', "{$f['name']} is missing or damaged, so nothing was published. Try uploading again." );
			}
			if ( $write && ! meshmail_write( "$dir/{$f['name']}", $data ) ) {
				return new WP_Error( 'meshmail', 'The files could not be saved. The site may be out of space. The version before is still published.' );
			}
		}
	}
	// The list goes last: until then, stations still see the version before.
	if ( ! meshmail_write( "$dir/release.json", $raw ) ) {
		return new WP_Error( 'meshmail', 'The list could not be saved. The version before is still published.' );
	}
	// Keep this version and the one before, for downloads already under way.
	$keep = array_column( $l['files'], 'name' );
	foreach ( $now ? $now['files'] : array() as $f ) {
		$keep[] = $f['name'];
	}
	foreach ( glob( "$dir/meshmail-*.bin" ) ?: array() as $old ) {
		if ( ! in_array( basename( $old ), $keep, true ) ) {
			@unlink( $old );
		}
	}
	$f   = reset( $l['files'] );
	$msg = "Version {$l['version']} is published.";
	foreach ( array( 'release.json' => hash( 'sha256', $raw ), $f['name'] => $f['sha256'] ) as $name => $hash ) {
		$r = wp_remote_get( $url . $name . '?t=' . time(), array( 'timeout' => 30, 'user-agent' => 'Meshmail/check' ) );
		if ( is_wp_error( $r ) || 200 !== wp_remote_retrieve_response_code( $r ) || hash( 'sha256', wp_remote_retrieve_body( $r ) ) !== $hash ) {
			$why = is_wp_error( $r ) ? $r->get_error_message() : 'answer ' . wp_remote_retrieve_response_code( $r );
			return "$msg But this site could not download $name from itself ($why). Check for updates in Meshmail to see whether stations can.";
		}
	}
	return "$msg A test download worked, so stations can get it now.";
}

add_action(
	'admin_menu',
	function () {
		add_management_page( 'Meshmail Updates', 'Meshmail Updates', MESHMAIL_CAP, 'meshmail-updates', 'meshmail_screen' );
	}
);

/** Takes one piece of the package. The last one publishes it. */
add_action(
	'wp_ajax_meshmail_piece',
	function () {
		if ( ! current_user_can( MESHMAIL_CAP ) || ! check_ajax_referer( 'meshmail', false, false ) ) {
			wp_send_json_error( 'Please reload this page and sign in again.', 403 );
		}
		$at    = isset( $_POST['at'] ) ? absint( $_POST['at'] ) : 0;
		$total = isset( $_POST['total'] ) ? absint( $_POST['total'] ) : 0;
		$tmp   = isset( $_FILES['piece']['tmp_name'] ) && is_uploaded_file( $_FILES['piece']['tmp_name'] ) ? $_FILES['piece']['tmp_name'] : '';
		if ( ! $tmp || $total < 1 || $total > MESHMAIL_MAX ) {
			wp_send_json_error( 'The upload did not arrive. Try again.' );
		}
		$name = 'meshmail_upload_' . get_current_user_id();
		$path = get_transient( $name );
		if ( 0 === $at ) {
			if ( $path ) {
				@unlink( $path );
			}
			$path = wp_tempnam( 'meshmail' );
			set_transient( $name, $path, HOUR_IN_SECONDS );
		}
		clearstatcache();
		// Pieces travel as base64 text. Web firewalls misread raw program data: a
		// line that happens to start with "--" looks like a broken upload to them.
		$piece = base64_decode( file_get_contents( $tmp ), true );
		if ( ! is_string( $piece ) || '' === $piece || ! $path || ! is_file( $path ) || filesize( $path ) !== $at || $at + strlen( $piece ) > $total
			|| strlen( $piece ) !== file_put_contents( $path, $piece, FILE_APPEND ) ) {
			wp_send_json_error( 'The upload was interrupted. Try again.' );
		}
		if ( $at + strlen( $piece ) < $total ) {
			wp_send_json_success( '' );
		}
		wp_raise_memory_limit( 'admin' );
		$r = meshmail_publish( $path );
		@unlink( $path );
		delete_transient( $name );
		if ( is_wp_error( $r ) ) {
			wp_send_json_error( $r->get_error_message() );
		}
		wp_send_json_success( $r );
	}
);

function meshmail_screen() {
	list( , $url ) = meshmail_folder();
	$now = meshmail_published();
	?>
	<div class="wrap">
		<h1>Meshmail Updates</h1>
		<?php if ( $now ) : ?>
			<p id="meshmail-now">Version <strong><?php echo esc_html( $now['version'] ); ?></strong> is published. Its signature is good until <?php echo esc_html( wp_date( get_option( 'date_format' ), strtotime( $now['expires'] ) ) ); ?>.</p>
		<?php else : ?>
			<p id="meshmail-now">No version is published yet.</p>
		<?php endif; ?>
		<h2>Publish a version</h2>
		<p><label for="meshmail-file">Choose the file whose name ends in <code>signed.zip</code>. Never upload your private key.</label></p>
		<p><input type="file" id="meshmail-file" accept=".zip"> <button type="button" class="button button-primary" id="meshmail-go">Publish</button></p>
		<div id="meshmail-say" role="status" aria-live="polite"></div>
		<h2>Address for stations</h2>
		<p><code><?php echo esc_html( $url ); ?></code></p>
		<p>This address is built into Meshmail, so keep it the same.</p>
	</div>
	<script>
	(function () {
		var go = document.getElementById('meshmail-go'), file = document.getElementById('meshmail-file'), box = document.getElementById('meshmail-say');
		var nonce = <?php echo wp_json_encode( wp_create_nonce( 'meshmail' ) ); ?>, to = <?php echo wp_json_encode( admin_url( 'admin-ajax.php' ) ); ?>, size = <?php echo (int) MESHMAIL_PIECE; ?>;
		function text(blob) { return new Promise(function (ok, bad) { var r = new FileReader(); r.onload = function () { ok(r.result.slice(r.result.indexOf(',') + 1)); }; r.onerror = function () { bad(new Error('The file could not be read.')); }; r.readAsDataURL(blob); }); }
		function say(text, kind) { var p = document.createElement('p'); p.textContent = text; box.className = kind ? 'notice inline notice-' + kind : ''; box.replaceChildren(p); }
		go.addEventListener('click', async function () {
			var f = file.files[0];
			if (!f) { say('Choose a file first.', 'error'); return; }
			if (!/\.zip$/i.test(f.name)) { say('That is not the signed version. Choose the file whose name ends in signed.zip.', 'error'); return; }
			go.disabled = true;
			try {
				for (var at = 0; at < f.size || at === 0; at += size) {
					say('Uploading: ' + Math.floor(100 * at / f.size) + '%');
					var d = new FormData(), r, j = null;
					d.append('action', 'meshmail_piece'); d.append('_ajax_nonce', nonce); d.append('at', at); d.append('total', f.size); d.append('piece', new Blob([await text(f.slice(at, at + size))], { type: 'text/plain' }), 'piece.txt');
					r = await fetch(to, { method: 'POST', body: d, credentials: 'same-origin' });
					var raw = await r.text();
					try { j = JSON.parse(raw); } catch (e) {}
					if (!j || typeof j !== 'object') {
						var said = (new DOMParser().parseFromString(raw, 'text/html').body.textContent || '').replace(/\s+/g, ' ').trim().slice(0, 300);
						throw new Error('The upload was blocked with error ' + r.status + ' at ' + Math.floor(100 * at / f.size) + '%, before it reached this plugin. Please send Claude this whole message. Server: ' + (r.headers.get('server') || 'not given') + '. It said: ' + (said || 'nothing'));
					}
					if (!j.success) throw new Error(j.data);
					if (j.data) say(j.data, /But this site/.test(j.data) ? 'warning' : 'success');
				}
				var page = new DOMParser().parseFromString(await (await fetch(location.href, { credentials: 'same-origin' })).text(), 'text/html').getElementById('meshmail-now');
				if (page) document.getElementById('meshmail-now').textContent = page.textContent;
			} catch (e) { say(e.message, 'error'); }
			go.disabled = false;
		});
	})();
	</script>
	<?php
}
