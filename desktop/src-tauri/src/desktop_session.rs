//! Keep one loopback connection open for the lifetime of this desktop process.
//! The Core may outlive the UI to finish jobs. Closing this socket releases
//! only its LAN session, including when the desktop process exits abnormally.
use std::io::{self, Read, Write};
use std::net::{SocketAddr, TcpStream};
use std::thread;
use std::time::{Duration, Instant};

fn loopback(addr: &str) -> Option<SocketAddr> {
    let addr = match addr.strip_prefix("localhost:") {
        Some(port) => SocketAddr::from(([127, 0, 0, 1], port.parse().ok()?)),
        None => addr.parse().ok()?,
    };
    (addr.ip().is_loopback() && addr.port() != 0).then_some(addr)
}

fn hold(addr: SocketAddr) -> io::Result<()> {
    let mut stream = TcpStream::connect_timeout(&addr, Duration::from_secs(1))?;
    stream.set_write_timeout(Some(Duration::from_secs(2)))?;
    stream.set_read_timeout(Some(Duration::from_secs(30)))?;
    write!(
        stream,
        "POST /api/mobile/desktop-session HTTP/1.1\r\nHost: {addr}\r\nContent-Type: application/json\r\nContent-Length: 0\r\nConnection: close\r\n\r\n"
    )?;
    let mut status = [0; 13];
    stream.read_exact(&mut status)?;
    if &status != b"HTTP/1.1 200 " {
        return Err(io::Error::new(io::ErrorKind::InvalidData, "session refused"));
    }
    // The only response data is a periodic heartbeat. Do not buffer it or
    // follow redirects. EOF and read timeouts both trigger reconnection.
    io::copy(&mut stream, &mut io::sink())?;
    Ok(())
}

pub fn start(addr: &str) {
    let Some(addr) = loopback(addr) else { return };
    thread::spawn(move || {
        let min = Duration::from_millis(250);
        let max = Duration::from_secs(10);
        let mut delay = min;
        loop {
            let started = Instant::now();
            let _ = hold(addr);
            if started.elapsed() >= max {
                delay = min;
            }
            thread::sleep(delay);
            delay = (delay * 2).min(max);
        }
    });
}

#[cfg(test)]
mod tests {
    use super::*;
    use std::io::{BufRead, BufReader};
    use std::net::TcpListener;

    #[test]
    fn rejects_remote_and_invalid_hosts() {
        for addr in ["10.0.0.1:80", "localhost.test:80", "0.0.0.0:80", "127.0.0.1:0", "[::]:80"] {
            assert!(loopback(addr).is_none());
        }
        for addr in ["localhost:47891", "127.0.0.1:47891", "[::1]:47891"] {
            assert!(loopback(addr).unwrap().ip().is_loopback());
        }
    }

    #[test]
    fn holds_until_core_disconnects() {
        let listener = TcpListener::bind("127.0.0.1:0").unwrap();
        let addr = listener.local_addr().unwrap();
        let worker = thread::spawn(move || hold(addr));
        let (mut client, _) = listener.accept().unwrap();
        client.set_read_timeout(Some(Duration::from_secs(2))).unwrap();
        let headers: Vec<_> = BufReader::new(&client).lines().map(Result::unwrap)
            .take_while(|line| !line.is_empty()).collect();
        assert_eq!(headers, [
            "POST /api/mobile/desktop-session HTTP/1.1",
            &format!("Host: {addr}"),
            "Content-Type: application/json",
            "Content-Length: 0",
            "Connection: close",
        ]);
        client.write_all(b"HTTP/1.1 200 OK\r\nConnection: close\r\n\r\n\n").unwrap();
        thread::sleep(Duration::from_millis(30));
        assert!(!worker.is_finished());
        drop(client);
        worker.join().unwrap().unwrap();
    }
}
