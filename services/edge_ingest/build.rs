fn main() -> Result<(), Box<dyn std::error::Error>> {
    // Compile SENTINEL protobuf definitions for evidence envelopes and
    // edge control messages.  Paths are relative to the workspace root which
    // is two directories up from services/edge_ingest/.
    //
    // If protoc is not installed (e.g. CI without protobuf-compiler or a
    // dev machine that hasn't installed it yet), we skip code generation and
    // emit a warning instead of failing the build.  The pre-generated stubs
    // in src/proto_gen/ are committed and remain usable.
    let proto_files = &[
        "../../proto/common.proto",
        "../../proto/evidence.proto",
        "../../proto/edge_control.proto",
    ];
    let include_dirs = &["../../proto"];

    // Tell Cargo to rerun this script when any proto source changes.
    println!("cargo:rerun-if-changed=../../proto/common.proto");
    println!("cargo:rerun-if-changed=../../proto/evidence.proto");
    println!("cargo:rerun-if-changed=../../proto/edge_control.proto");
    println!("cargo:rerun-if-changed=../../proto");

    // Attempt compilation; skip gracefully when protoc is absent so that
    // `cargo check` / `cargo build` still succeed using committed stubs.
    match tonic_build::configure()
        .build_server(false) // This service is a client (producer), not a server
        .build_client(true)
        .out_dir("src/proto_gen")
        .compile(proto_files, include_dirs)
    {
        Ok(()) => {}
        Err(e) => {
            let msg = e.to_string();
            if msg.contains("protoc") || msg.contains("Could not find") {
                println!(
                    "cargo:warning=protoc not found — skipping proto codegen. \
                     Install protobuf-compiler or set PROTOC env var to regenerate stubs. \
                     Committed stubs in src/proto_gen/ will be used. Error: {msg}"
                );
            } else {
                return Err(Box::new(e));
            }
        }
    }

    Ok(())
}
