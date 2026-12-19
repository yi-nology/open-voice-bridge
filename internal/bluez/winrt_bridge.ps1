param(
    [string]$Mode = "list",
    [string]$Address = ""
)

$ErrorActionPreference = "Stop"
[Console]::InputEncoding = [System.Text.UTF8Encoding]::new($false)
[Console]::OutputEncoding = [System.Text.UTF8Encoding]::new($false)

$script:OutLock = [object]::new()
function Emit-Json($obj) {
    $line = $obj | ConvertTo-Json -Compress -Depth 4
    [System.Threading.Monitor]::Enter($script:OutLock)
    try {
        [Console]::Out.WriteLine($line)
        [Console]::Out.Flush()
    } finally {
        [System.Threading.Monitor]::Exit($script:OutLock)
    }
}

function List-BleDevices {
    $selector = [Windows.Devices.Bluetooth.BluetoothLEDevice]::GetDeviceSelectorFromPairingState($true)
    $op = [Windows.Devices.Enumeration.DeviceInformation]::FindAllAsync($selector)
    $op.AsTask().Wait()
    $result = @()
    foreach ($di in $op.GetResults()) {
        $dev = $null
        try {
            $devOp = [Windows.Devices.Bluetooth.BluetoothLEDevice]::FromIdAsync($di.Id)
            $devOp.AsTask().Wait()
            $dev = $devOp.GetResults()
            if ($null -eq $dev) { continue }
            $hex = ("{0:X12}" -f $dev.BluetoothAddress)
            $mac = ($hex -replace '(..)(?!$)', '$1:')
            $result += @{
                address   = $mac
                name      = $di.Name
                connected = ($dev.ConnectionStatus -eq [Windows.Devices.Bluetooth.BluetoothConnectionStatus]::Connected)
                paired    = $true
            }
        } catch {} finally {
            if ($null -ne $dev) { $dev.Dispose() }
        }
    }
    Emit-Json @{ type = "devices"; devices = $result }
}

function Connect-Atvv([string]$Mac) {
    $clean = ($Mac -replace '[:-]', '').Trim()
    $addr = [Convert]::ToUInt64($clean, 16)
    $devOp = [Windows.Devices.Bluetooth.BluetoothLEDevice]::FromBluetoothAddressAsync($addr)
    $devOp.AsTask().Wait()
    $dev = $devOp.GetResults()
    if ($null -eq $dev) {
        Emit-Json @{ type = "error"; msg = "BluetoothLEDevice not found" }
        exit 2
    }

    $svc = $null
    $txChar = $null
    $audioChar = $null
    $ctlChar = $null
    $connHandler = $null
    $audioHandler = $null
    $ctlHandler = $null

    try {
        $connHandler = {
            param($sender, $args)
            if ($sender.ConnectionStatus -eq [Windows.Devices.Bluetooth.BluetoothConnectionStatus]::Disconnected) {
                Emit-Json @{ type = "disconnected"; msg = "BLE disconnected" }
            }
        }
        $dev.add_ConnectionStatusChanged($connHandler)

        $svcGuid = [Guid]"ab5e0001-5a21-4f05-bc7d-af01f617b664"
        $txGuid = [Guid]"ab5e0002-5a21-4f05-bc7d-af01f617b664"
        $audioGuid = [Guid]"ab5e0003-5a21-4f05-bc7d-af01f617b664"
        $ctlGuid = [Guid]"ab5e0004-5a21-4f05-bc7d-af01f617b664"

        $svcOp = $dev.GetGattServicesForUuidAsync($svcGuid, [Windows.Devices.Bluetooth.BluetoothCacheMode]::Uncached)
        $svcOp.AsTask().Wait()
        $services = $svcOp.GetResults().Services
        if ($services.Count -eq 0) {
            Emit-Json @{ type = "error"; msg = "ATVV GATT service ab5e0001 not found" }
            exit 3
        }
        $svc = $services[0]

        function Get-Char($g) {
            $op = $svc.GetCharacteristicsForUuidAsync($g, [Windows.Devices.Bluetooth.BluetoothCacheMode]::Uncached)
            $op.AsTask().Wait()
            $chars = $op.GetResults().Characteristics
            if ($chars.Count -eq 0) { return $null }
            return $chars[0]
        }

        $txChar = Get-Char $txGuid
        $audioChar = Get-Char $audioGuid
        $ctlChar = Get-Char $ctlGuid
        if ($null -eq $txChar -or $null -eq $audioChar -or $null -eq $ctlChar) {
            Emit-Json @{ type = "error"; msg = "ATVV GATT characteristics missing" }
            exit 4
        }

        $audioHandler = {
            param($sender, $args)
            $reader = [Windows.Storage.Streams.DataReader]::FromBuffer($args.CharacteristicValue)
            try {
                $len = $reader.UnconsumedBufferLength
                if ($len -gt 0) {
                    $bytes = New-Object byte[] $len
                    $reader.ReadBytes($bytes)
                    Emit-Json @{ type = "audio"; data = ([BitConverter]::ToString($bytes) -replace '-', '') }
                }
            } finally {
                $reader.Dispose()
            }
        }
        $ctlHandler = {
            param($sender, $args)
            $reader = [Windows.Storage.Streams.DataReader]::FromBuffer($args.CharacteristicValue)
            try {
                $len = $reader.UnconsumedBufferLength
                if ($len -gt 0) {
                    $bytes = New-Object byte[] $len
                    $reader.ReadBytes($bytes)
                    Emit-Json @{ type = "control"; data = ([BitConverter]::ToString($bytes) -replace '-', '') }
                }
            } finally {
                $reader.Dispose()
            }
        }

        $audioChar.add_ValueChanged($audioHandler)
        $ctlChar.add_ValueChanged($ctlHandler)
        $notifyVal = [Windows.Devices.Bluetooth.GenericAttributeProfile.GattClientCharacteristicConfigurationDescriptorValue]::Notify
        $stAudio = $audioChar.WriteClientCharacteristicConfigurationDescriptorAsync($notifyVal).AsTask().GetAwaiter().GetResult()
        $stCtl = $ctlChar.WriteClientCharacteristicConfigurationDescriptorAsync($notifyVal).AsTask().GetAwaiter().GetResult()
        $okStatus = [Windows.Devices.Bluetooth.GenericAttributeProfile.GattCommunicationStatus]::Success
        if ($stAudio -ne $okStatus -or $stCtl -ne $okStatus) {
            Emit-Json @{ type = "error"; msg = "failed to subscribe ATVV notifications (audio=$stAudio control=$stCtl)" }
            exit 5
        }

        Emit-Json @{ type = "ready" }

        while ($true) {
            $line = [Console]::In.ReadLine()
            if ($null -eq $line -or $line -eq "quit") { break }
            if ($line.StartsWith("tx ")) {
                $hex = $line.Substring(3).Trim()
                if ($hex.Length -gt 0 -and ($hex.Length % 2) -eq 0) {
                    try {
                        $bytes = for ($i = 0; $i -lt $hex.Length; $i += 2) { [Convert]::ToByte($hex.Substring($i, 2), 16) }
                        $writer = [Windows.Storage.Streams.DataWriter]::new()
                        try {
                            $writer.WriteBytes($bytes)
                            $buf = $writer.DetachBuffer()
                            $txStatus = $txChar.WriteValueAsync($buf, [Windows.Devices.Bluetooth.GenericAttributeProfile.GattWriteOption]::WriteWithResponse).AsTask().GetAwaiter().GetResult()
                            if ($txStatus -ne $okStatus) {
                                Emit-Json @{ type = "error"; msg = "ATVV TX write failed: $txStatus" }
                            }
                        } finally {
                            $writer.Dispose()
                        }
                    } catch {
                        Emit-Json @{ type = "error"; msg = "ATVV TX exception: $($_.Exception.Message)" }
                    }
                }
            }
        }
    } finally {
        if ($null -ne $audioChar -and $null -ne $audioHandler) {
            try { $audioChar.remove_ValueChanged($audioHandler) } catch {}
        }
        if ($null -ne $ctlChar -and $null -ne $ctlHandler) {
            try { $ctlChar.remove_ValueChanged($ctlHandler) } catch {}
        }
        if ($null -ne $dev -and $null -ne $connHandler) {
            try { $dev.remove_ConnectionStatusChanged($connHandler) } catch {}
        }
        if ($null -ne $audioChar) { $audioChar.Dispose() }
        if ($null -ne $ctlChar) { $ctlChar.Dispose() }
        if ($null -ne $txChar) { $txChar.Dispose() }
        if ($null -ne $svc) { $svc.Dispose() }
        if ($null -ne $dev) { $dev.Dispose() }
    }
}

if ($Mode -eq "connect") {
    Connect-Atvv $Address
} else {
    List-BleDevices
}
