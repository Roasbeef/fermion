"""Adapt the pinned benchmark to keep its server resident across wallet reads."""

from prepare_fixture import replace_once


def adapt_workload(path):
    source = path.read_text()
    start = source.index("pub fn run_simple_ypir_on_params")
    end = source.index("pub fn run_ypir_on_params", start)
    driver = source[start:end]
    driver = replace_once(
        driver,
        "    let mut rng = thread_rng();",
        """    use std::io::{BufRead, Write};
    use std::os::raw::c_long;
    extern "C" { fn clock() -> c_long; }
    // Linux clock() returns process CPU time in microseconds.
    let cpu_us = || unsafe { clock() };
    let stdin = std::io::stdin();
    let mut requests = stdin.lock().lines();
    let stdout = std::io::stdout();
    let mut replies = stdout.lock();""",
    )
    driver = replace_once(
        driver,
        "    let now = Instant::now();\n    type T = u16;\n"
        "    let pt_iter = std::iter::repeat_with(|| (T::sample() as u64 % params.pt_modulus) as T);",
        """    let now = Instant::now();
    let load_cpu_start = cpu_us();
    type T = u16;
    let fixture = std::fs::read(std::env::var("FERMION_YPIR_ROWS").unwrap()).unwrap();
    let row_bytes = db_cols * 14 / 8;
    assert_eq!(params.pt_modulus, 1 << 14);
    assert_eq!(fixture.len(), db_rows * row_bytes);
    let pt_iter = (0..db_rows * db_cols).map(|i| read_bits(&fixture, i * 14, 14) as T);""",
    )
    driver = replace_once(
        driver,
        '    debug!("Created server in {} us", now.elapsed().as_micros());',
        """    let load_wall_us = now.elapsed().as_micros();
    let load_cpu_us = cpu_us() - load_cpu_start;
    // The server owns the encoded database, so release the staging image.
    drop(fixture);""",
    )
    driver = replace_once(
        driver,
        """    let mut measurements = vec![Measurement::default(); trials + 1];

    let start_offline_comp = Instant::now();
    let offline_values =
        y_server.perform_offline_precomputation_simplepir(Some(&mut measurements[0]));
    let offline_server_time_ms = start_offline_comp.elapsed().as_millis();""",
        """    let mut measurement = Measurement::default();
    let start_offline_comp = Instant::now();
    let offline_cpu_start = cpu_us();
    let offline_values =
        y_server.perform_offline_precomputation_simplepir(Some(&mut measurement));
    let offline_wall_us = start_offline_comp.elapsed().as_micros();
    let offline_cpu_us = cpu_us() - offline_cpu_start;
    writeln!(replies, "ready {} {} {} {} {} {} {}", db_rows, row_bytes,
        db_rows_padded * db_cols * std::mem::size_of::<T>(),
        load_wall_us, load_cpu_us, offline_wall_us, offline_cpu_us).unwrap();
    replies.flush().unwrap();""",
    )
    driver = replace_once(
        driver,
        """    for trial in 0..trials + 1 {
        debug!("trial: {}", trial);
        let mut measurement = &mut measurements[trial];
        measurement.offline.server_time_ms = offline_server_time_ms as usize;""",
        """    let _ = trials;
    while let Some(line) = requests.next() {
        let target: usize = line.unwrap().parse().unwrap();
        assert!(target < db_rows);
        let mut measurement = Measurement::default();
        let mut query_wall_us = 0;""",
    )
    driver = replace_once(
        driver,
        "            let target_idx: usize = rng.gen::<usize>() % (db_rows * db_cols);",
        "            let target_idx = target * db_cols;",
    )
    driver = replace_once(
        driver,
        "            measurement.online.client_query_gen_time_ms = start.elapsed().as_millis() as usize;",
        "            query_wall_us = start.elapsed().as_micros();",
    )
    driver = replace_once(
        driver,
        """        let offline_values = offline_values.clone();

        // ================================================================""",
        """        // The reference online computation takes immutable precomputed values.
        // Reuse that state across requests.

        // ================================================================""",
    )
    driver = replace_once(
        driver,
        "        let start_online_comp = Instant::now();",
        """        let start_online_comp = Instant::now();
        let online_cpu_start = cpu_us();""",
    )
    driver = replace_once(
        driver,
        "        let online_server_time_ms = start_online_comp.elapsed().as_millis();",
        """        let online_wall_us = start_online_comp.elapsed().as_micros();
        let online_cpu_us = cpu_us() - online_cpu_start;""",
    )
    driver = replace_once(
        driver,
        """            let corr_result = y_server
                .get_row(target_row)
                .iter()
                .map(|x| x.to_u64())
                .collect::<Vec<_>>();""",
        "            assert_eq!(target_row, target);",
    )
    driver = driver[:driver.index("            let final_result = outer_ct.as_slice();")] + """            let recovered = u64s_to_contiguous_bytes(&outer_ct, 14);
            assert_eq!(recovered.len(), row_bytes);
            let decode_wall_us = start_decode.elapsed().as_micros();
            writeln!(replies, "row {} {} {} {} {} {} {}", target,
                online_upload_bytes, online_download_bytes, query_wall_us,
                online_wall_us, online_cpu_us, decode_wall_us).unwrap();
            replies.write_all(&recovered).unwrap();
            replies.flush().unwrap();
        }
    }
    Measurement::default()
}

"""
    path.write_text(source[:start] + driver + source[end:])
