use anyhow::{Result, bail};
use std::net::{IpAddr, SocketAddr};

/// Validates that `addr` is a strict loopback `host:port` address (localhost, 127.0.0.1, ::1, etc.).
pub fn validate_loopback_addr(addr: &str) -> Result<SocketAddr> {
    let trimmed = addr.trim();
    if trimmed.is_empty() {
        bail!("listenAddr must not be empty");
    }

    let (host, port_str) = split_host_port(trimmed)?;
    let port: u16 = port_str
        .parse()
        .map_err(|_| anyhow::anyhow!("invalid port in listenAddr: {port_str}"))?;
    if port == 0 {
        bail!("listenAddr port must be between 1 and 65535");
    }

    if host.eq_ignore_ascii_case("localhost") {
        return Ok(SocketAddr::from(([127, 0, 0, 1], port)));
    }

    let ip: IpAddr = host
        .parse()
        .map_err(|_| anyhow::anyhow!("listenAddr host must be localhost or a loopback IP, got: {host}"))?;
    if !ip.is_loopback() {
        bail!("forbidden non-loopback listenAddr: {trimmed} (loopback only)");
    }

    Ok(SocketAddr::new(ip, port))
}

pub fn split_host_port(addr: &str) -> Result<(&str, &str)> {
    if let Some(rest) = addr.strip_prefix('[') {
        let end = rest
            .find(']')
            .ok_or_else(|| anyhow::anyhow!("missing closing bracket in {addr}"))?;
        let host = &rest[..end];
        let after = &rest[end + 1..];
        let port = after
            .strip_prefix(':')
            .ok_or_else(|| anyhow::anyhow!("missing port in {addr}"))?;
        return Ok((host, port));
    }
    let idx = addr
        .rfind(':')
        .ok_or_else(|| anyhow::anyhow!("missing port in {addr}"))?;
    let host = &addr[..idx];
    let port = &addr[idx + 1..];
    if host.is_empty() || host.contains(':') {
        bail!("invalid host:port format: {addr}");
    }
    Ok((host, port))
}

/// Validates an HTTP `Host` header against expected listen address or loopback hosts.
pub fn is_valid_loopback_host_header(host_header: &str, listen_addr: &str) -> bool {
    let trimmed = host_header.trim();
    if trimmed.is_empty() {
        return false;
    }
    if trimmed.eq_ignore_ascii_case(listen_addr.trim()) {
        return true;
    }
    let (host, port_opt) = if let Some(rest) = trimmed.strip_prefix('[') {
        if let Some(end) = rest.find(']') {
            let h = &rest[..end];
            let p = rest[end + 1..].strip_prefix(':');
            (h, p)
        } else {
            return false;
        }
    } else if let Some((h, p)) = trimmed.rsplit_once(':') {
        (h, Some(p))
    } else {
        (trimmed, None)
    };

    if let Some(p) = port_opt
        && p.parse::<u16>().is_err()
    {
        return false;
    }

    host.eq_ignore_ascii_case("localhost")
        || host == "127.0.0.1"
        || host == "::1"
        || host
            .parse::<IpAddr>()
            .map(|ip| ip.is_loopback())
            .unwrap_or(false)
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn loopback_validation() {
        assert!(validate_loopback_addr("127.0.0.1:3778").is_ok());
        assert!(validate_loopback_addr("localhost:3778").is_ok());
        assert!(validate_loopback_addr("[::1]:3778").is_ok());
        assert!(validate_loopback_addr("0.0.0.0:3778").is_err());
        assert!(validate_loopback_addr("192.168.1.5:3778").is_err());
        assert!(validate_loopback_addr("127.0.0.1:0").is_err());
    }

    #[test]
    fn host_header_validation() {
        assert!(is_valid_loopback_host_header("127.0.0.1:3778", "127.0.0.1:3778"));
        assert!(is_valid_loopback_host_header("localhost:3778", "127.0.0.1:3778"));
        assert!(is_valid_loopback_host_header("[::1]:3778", "127.0.0.1:3778"));
        assert!(!is_valid_loopback_host_header("evil.com", "127.0.0.1:3778"));
        assert!(!is_valid_loopback_host_header("127.0.0.1:abc", "127.0.0.1:3778"));
    }
}
