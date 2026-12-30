import Foundation

/// Only the protobuf primitives used by socket.proto. Keep unknown fields forward-compatible.
struct PushWire {
    private enum Value {
        case number(UInt64), bytes(Data), fixed
    }
    private var values: [Int: [Value]] = [:]

    init(_ payload: Data) throws {
        guard payload.count <= 4 * 1024 * 1024 else { throw Lark.ClientError.invalidResponse }
        var index = payload.startIndex
        func varint() throws -> UInt64 {
            var value: UInt64 = 0
            for shift in stride(from: 0, through: 63, by: 7) {
                guard index < payload.endIndex else { throw Lark.ClientError.invalidResponse }
                let byte = payload[index]
                index += 1
                guard shift < 63 || byte <= 1 else { throw Lark.ClientError.invalidResponse }
                value |= UInt64(byte & 127) << shift
                if byte < 128 { return value }
            }
            throw Lark.ClientError.invalidResponse
        }
        func read(_ size: UInt64) throws -> Data {
            guard size <= UInt64(payload.endIndex - index) else { throw Lark.ClientError.invalidResponse }
            let end = index + Int(size)
            defer { index = end }
            return payload[index..<end]
        }
        var count = 0
        while index < payload.endIndex {
            let tag = try varint()
            count += 1
            guard tag >= 8, tag <= UInt32.max, count <= 65536 else { throw Lark.ClientError.invalidResponse }
            let value: Value
            switch tag & 7 {
            case 0: value = .number(try varint())
            case 1, 5:
                _ = try read(tag & 7 == 1 ? 8 : 4)
                value = .fixed
            case 2: value = .bytes(try read(varint()))
            default: throw Lark.ClientError.invalidResponse
            }
            values[Int(tag >> 3), default: []].append(value)
        }
    }

    private func number(_ field: Int) throws -> UInt64 {
        guard let value = values[field]?.last else { return 0 }
        guard case let .number(number) = value else { throw Lark.ClientError.invalidResponse }
        return number
    }

    private func bytes(_ field: Int) throws -> [Data] {
        try (values[field] ?? []).map {
            guard case let .bytes(bytes) = $0 else { throw Lark.ClientError.invalidResponse }
            return bytes
        }
    }

    func int64(_ field: Int) throws -> String { String(Int64(bitPattern: try number(field))) }
    func int32(_ field: Int) throws -> Int32 { Int32(truncatingIfNeeded: try number(field)) }
    func bool(_ field: Int) throws -> Bool { try number(field) != 0 }
    func base64(_ field: Int) throws -> String { try bytes(field).last?.base64EncodedString() ?? "" }
    func child(_ field: Int) throws -> PushWire? { try bytes(field).last.map(PushWire.init) }
    func children(_ field: Int) throws -> [PushWire] { try bytes(field).map(PushWire.init) }
    func string(_ field: Int) throws -> String { try strings(field).last ?? "" }

    func strings(_ field: Int) throws -> [String] {
        try bytes(field).map {
            guard let string = String(data: $0, encoding: .utf8) else { throw Lark.ClientError.invalidResponse }
            return string
        }
    }

    func dictionary(_ field: Int) throws -> [String: String] {
        var result: [String: String] = [:]
        for entry in try children(field) {
            result[try entry.string(1)] = try entry.string(2)
        }
        return result
    }

    func timestamp(_ field: Int) throws -> String? {
        guard let stamp = try child(field) else { return nil }
        let seconds = Int64(bitPattern: try stamp.number(1))
        let nanos = try stamp.int32(2)
        guard (-62135596800...253402300799).contains(seconds), (0..<1_000_000_000).contains(nanos) else {
            throw Lark.ClientError.invalidResponse
        }
        let date = Date(timeIntervalSince1970: Double(seconds)).ISO8601Format()
        return nanos == 0 ? date : String(date.dropLast()) + String(format: ".%09dZ", nanos)
    }
}
